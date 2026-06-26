package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	log "github.com/sirupsen/logrus"
	"github.com/ssw-cloud/v2mieru/internal/conf"
	panel "github.com/ssw-cloud/v2mieru/internal/panel"
)

type Mita struct {
	node       *panel.NodeInfo
	runtime    conf.RuntimeConfig
	workDir    string
	configPath string
	statePath  string

	mu              sync.Mutex
	users           map[string]panel.UserInfo
	uuidByName      map[string]string
	trafficBaseline map[string]trafficTotal
	pending         map[string]trafficDelta
	online          map[string]time.Time
	aliveList       map[int]int
	lastConfigHash  string
	started         bool
}

type trafficTotal struct {
	Upload   int64
	Download int64
}

type trafficDelta struct {
	UID      int
	UUID     string
	Upload   int64
	Download int64
}

type mitaMetrics struct {
	Users map[string]struct {
		DownloadBytes int64 `json:"DownloadBytes"`
		UploadBytes   int64 `json:"UploadBytes"`
	} `json:"users"`
}

func NewMita(node *panel.NodeInfo, users []panel.UserInfo, alive map[int]int, cfg conf.RuntimeConfig) *Mita {
	workDir := filepath.Join(cfg.WorkingDir, fmt.Sprintf("node-%d", node.Id))
	m := &Mita{
		node:            node,
		runtime:         cfg,
		workDir:         workDir,
		configPath:      filepath.Join(workDir, "server_config.json"),
		statePath:       filepath.Join(workDir, "applied-users.json"),
		users:           make(map[string]panel.UserInfo, len(users)),
		uuidByName:      make(map[string]string, len(users)),
		trafficBaseline: map[string]trafficTotal{},
		pending:         map[string]trafficDelta{},
		online:          map[string]time.Time{},
		aliveList:       cloneAliveList(alive),
	}
	m.replaceUsersLocked(users)
	return m
}

func (m *Mita) Start(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := os.MkdirAll(m.workDir, 0755); err != nil {
		return fmt.Errorf("create work dir failed: %w", err)
	}
	if m.runtime.ManageMita {
		if err := m.ensureDaemonLocked(ctx); err != nil {
			return err
		}
	}
	if err := m.applyConfigLocked(ctx, false); err != nil {
		return err
	}
	if m.runtime.ManageMita {
		if err := m.runMita(ctx, "start"); err != nil {
			return fmt.Errorf("start mita failed: %w", err)
		}
		m.started = true
	}
	log.WithFields(log.Fields{
		"node_id": m.node.Id,
		"config":  m.configPath,
	}).Info("mita runtime started")
	return nil
}

func (m *Mita) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.runtime.ManageMita && m.started {
		err := m.runMita(context.Background(), "stop")
		m.started = false
		return err
	}
	return nil
}

func (m *Mita) SetAliveList(alive map[int]int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.aliveList = cloneAliveList(alive)
}

func (m *Mita) UpdateUsers(added, deleted, modified, full []panel.UserInfo) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if full != nil {
		m.replaceUsersLocked(full)
	} else {
		for _, user := range deleted {
			m.deleteUserLocked(user)
		}
		for _, user := range added {
			m.upsertUserLocked(user)
		}
		for _, user := range modified {
			m.upsertUserLocked(user)
		}
	}
	return m.applyConfigLocked(context.Background(), true)
}

func (m *Mita) GetUserTrafficSlice(ctx context.Context, reportMin int) ([]panel.UserTraffic, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	metrics, err := m.getMetrics(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	for name, total := range metrics {
		base, hasBase := m.trafficBaseline[name]
		if !hasBase {
			m.trafficBaseline[name] = total
			continue
		}
		up := total.Upload - base.Upload
		down := total.Download - base.Download
		if up < 0 || down < 0 {
			up = max(up, 0)
			down = max(down, 0)
		}
		m.trafficBaseline[name] = total
		if up == 0 && down == 0 {
			continue
		}
		uuid, ok := m.uuidByName[name]
		if !ok {
			continue
		}
		user := m.users[uuid]
		delta := m.pending[uuid]
		delta.UID = user.Id
		delta.UUID = uuid
		delta.Upload += up
		delta.Download += down
		m.pending[uuid] = delta
		m.online[uuid] = now
	}

	threshold := int64(reportMin) * 1000
	out := make([]panel.UserTraffic, 0, len(m.pending))
	for uuid, delta := range m.pending {
		if delta.Upload+delta.Download <= threshold {
			continue
		}
		out = append(out, panel.UserTraffic{
			UID:      delta.UID,
			UUID:     uuid,
			Upload:   delta.Upload,
			Download: delta.Download,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].UID < out[j].UID
	})
	return out, nil
}

func (m *Mita) ConfirmUserTraffic(reported []panel.UserTraffic) {
	if len(reported) == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, traffic := range reported {
		uuid := traffic.UUID
		if uuid == "" {
			uuid = m.uuidByUIDLocked(traffic.UID)
		}
		if uuid == "" {
			continue
		}
		delta, ok := m.pending[uuid]
		if !ok {
			continue
		}
		delta.Upload = subtractReported(delta.Upload, traffic.Upload)
		delta.Download = subtractReported(delta.Download, traffic.Download)
		if delta.Upload == 0 && delta.Download == 0 {
			delete(m.pending, uuid)
		} else {
			m.pending[uuid] = delta
		}
	}
}

func (m *Mita) GetOnlineDevice() []panel.OnlineUser {
	m.mu.Lock()
	defer m.mu.Unlock()
	cutoff := time.Now().Add(-2 * m.node.PushInterval)
	if m.node.PushInterval <= 0 {
		cutoff = time.Now().Add(-2 * time.Minute)
	}
	out := make([]panel.OnlineUser, 0, len(m.online))
	for uuid, seenAt := range m.online {
		if seenAt.Before(cutoff) {
			delete(m.online, uuid)
			continue
		}
		user, ok := m.users[uuid]
		if !ok || user.Id == 0 {
			continue
		}
		out = append(out, panel.OnlineUser{
			UID: user.Id,
			IP:  fmt.Sprintf("unknown_%d", m.node.Id),
		})
	}
	return out
}

func (m *Mita) replaceUsersLocked(users []panel.UserInfo) {
	m.users = make(map[string]panel.UserInfo, len(users))
	m.uuidByName = make(map[string]string, len(users))
	for _, user := range users {
		m.upsertUserLocked(user)
	}
}

func (m *Mita) upsertUserLocked(user panel.UserInfo) {
	if user.Uuid == "" {
		return
	}
	m.users[user.Uuid] = user
	name := credentialValue(user, m.runtime.UserNameSource)
	if name != "" {
		m.uuidByName[name] = user.Uuid
	}
}

func (m *Mita) deleteUserLocked(user panel.UserInfo) {
	delete(m.users, user.Uuid)
	name := credentialValue(user, m.runtime.UserNameSource)
	if name != "" {
		delete(m.uuidByName, name)
	}
	delete(m.online, user.Uuid)
}

func (m *Mita) uuidByUIDLocked(uid int) string {
	for uuid, user := range m.users {
		if user.Id == uid {
			return uuid
		}
	}
	return ""
}

func (m *Mita) applyConfigLocked(ctx context.Context, usersOnly bool) error {
	userList := make([]panel.UserInfo, 0, len(m.users))
	for _, user := range m.users {
		userList = append(userList, user)
	}
	sort.Slice(userList, func(i, j int) bool {
		return userList[i].Id < userList[j].Id
	})
	cfg, err := buildMitaConfig(m.node, userList, m.runtime)
	if err != nil {
		return err
	}
	desiredNames := make([]string, 0, len(cfg.Users))
	for _, user := range cfg.Users {
		desiredNames = append(desiredNames, user.Name)
	}
	if err := m.deleteStaleAppliedUsersLocked(ctx, desiredNames); err != nil {
		return err
	}
	body, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	hash := fmt.Sprintf("%x", sha256.Sum256(body))
	if hash == m.lastConfigHash {
		return nil
	}
	if err := os.WriteFile(m.configPath, append(body, '\n'), 0600); err != nil {
		return fmt.Errorf("write mita config failed: %w", err)
	}
	if err := m.runMita(ctx, "apply", "config", m.configPath); err != nil {
		return fmt.Errorf("apply mita config failed: %w", err)
	}
	if m.runtime.ManageMita && m.started {
		if usersOnly {
			if err := m.runMita(ctx, "reload"); err != nil {
				return fmt.Errorf("reload mita failed: %w", err)
			}
		} else {
			if err := m.restartLocked(ctx); err != nil {
				return err
			}
		}
	}
	m.lastConfigHash = hash
	if err := m.saveAppliedUserNamesLocked(desiredNames); err != nil {
		log.WithError(err).Warn("save applied users state failed")
	}
	return nil
}

func (m *Mita) deleteStaleAppliedUsersLocked(ctx context.Context, desiredNames []string) error {
	appliedNames, err := m.loadAppliedUserNamesLocked()
	if err != nil {
		return err
	}
	if len(appliedNames) == 0 {
		return nil
	}
	desired := make(map[string]struct{}, len(desiredNames))
	for _, name := range desiredNames {
		desired[name] = struct{}{}
	}
	stale := make([]string, 0)
	for _, name := range appliedNames {
		if _, ok := desired[name]; !ok {
			stale = append(stale, name)
		}
	}
	if len(stale) == 0 {
		return nil
	}
	sort.Strings(stale)
	args := append([]string{"delete", "user"}, stale...)
	if err := m.runMita(ctx, args...); err != nil {
		return fmt.Errorf("delete stale mita users failed: %w", err)
	}
	log.WithFields(log.Fields{
		"node_id": m.node.Id,
		"count":   len(stale),
	}).Info("deleted stale mita users")
	return nil
}

func (m *Mita) loadAppliedUserNamesLocked() ([]string, error) {
	body, err := os.ReadFile(m.statePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read applied users state failed: %w", err)
	}
	var names []string
	if err := json.Unmarshal(body, &names); err != nil {
		return nil, fmt.Errorf("decode applied users state failed: %w", err)
	}
	return names, nil
}

func (m *Mita) saveAppliedUserNamesLocked(names []string) error {
	names = append([]string(nil), names...)
	sort.Strings(names)
	body, err := json.MarshalIndent(names, "", "  ")
	if err != nil {
		return err
	}
	tmpPath := m.statePath + ".tmp"
	if err := os.WriteFile(tmpPath, append(body, '\n'), 0600); err != nil {
		return err
	}
	return os.Rename(tmpPath, m.statePath)
}

func (m *Mita) ensureDaemonLocked(ctx context.Context) error {
	if _, err := m.runMitaOutput(ctx, "status"); err == nil {
		return nil
	}
	out, err := runSystemctl(ctx, "restart", m.runtime.MitaService)
	if err != nil {
		return fmt.Errorf("restart mita daemon failed: %w: %s", err, shortOutput(out))
	}

	var lastErr error
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := m.runMitaOutput(ctx, "status"); err == nil {
			return nil
		} else {
			lastErr = err
		}
		time.Sleep(500 * time.Millisecond)
	}
	if lastErr != nil {
		return fmt.Errorf("mita daemon is not ready: %w", lastErr)
	}
	return fmt.Errorf("mita daemon is not ready")
}

func (m *Mita) restartLocked(ctx context.Context) error {
	if err := m.runMita(ctx, "stop"); err != nil {
		log.WithError(err).Warn("stop mita before restart failed")
	}
	if err := m.runMita(ctx, "start"); err != nil {
		return fmt.Errorf("restart mita failed: %w", err)
	}
	return nil
}

func (m *Mita) getMetrics(ctx context.Context) (map[string]trafficTotal, error) {
	out, err := m.runMitaOutput(ctx, "get", "metrics")
	if err != nil {
		return nil, err
	}
	start := bytes.IndexByte(out, '{')
	if start < 0 {
		return nil, fmt.Errorf("mita metrics output does not contain JSON")
	}
	var metrics mitaMetrics
	if err := json.Unmarshal(out[start:], &metrics); err != nil {
		return nil, fmt.Errorf("decode mita metrics failed: %w", err)
	}
	result := make(map[string]trafficTotal, len(metrics.Users))
	for user, data := range metrics.Users {
		result[user] = trafficTotal{
			Upload:   data.UploadBytes,
			Download: data.DownloadBytes,
		}
	}
	return result, nil
}

func (m *Mita) runMita(ctx context.Context, args ...string) error {
	_, err := m.runMitaOutput(ctx, args...)
	return err
}

func (m *Mita) runMitaOutput(ctx context.Context, args ...string) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, m.runtime.MitaPath, args...)
	cmd.Dir = m.workDir
	out, err := cmd.CombinedOutput()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return out, ctx.Err()
	}
	if err != nil {
		return out, fmt.Errorf("%s %s failed: %w: %s", m.runtime.MitaPath, strings.Join(args, " "), err, shortOutput(out))
	}
	return out, nil
}

func runSystemctl(ctx context.Context, args ...string) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, "systemctl", args...)
	out, err := cmd.CombinedOutput()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return out, ctx.Err()
	}
	return out, err
}

func subtractReported(current, reported int64) int64 {
	if reported <= 0 {
		return current
	}
	if current <= reported {
		return 0
	}
	return current - reported
}

func shortOutput(out []byte) string {
	text := strings.TrimSpace(string(out))
	if len(text) > 512 {
		return text[:512]
	}
	return text
}

func cloneAliveList(in map[int]int) map[int]int {
	out := make(map[int]int, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

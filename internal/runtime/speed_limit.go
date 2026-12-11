package runtime

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/ssw-cloud/v2mieru/internal/conf"
	panel "github.com/ssw-cloud/v2mieru/internal/panel"
)

type mitaSpeedLimitConfig struct {
	Users map[string]int `json:"users"`
}

func nodeSpeedLimitMbps(node *panel.NodeInfo) int {
	if node == nil {
		return 0
	}
	return minPositiveInt(node.SpeedLimit, node.BaseConfig.SpeedLimit)
}

func effectiveSpeedLimitMbps(nodeLimit, userLimit int) int {
	return minPositiveInt(nodeLimit, userLimit)
}

func minPositiveInt(a, b int) int {
	switch {
	case a > 0 && b > 0:
		if a < b {
			return a
		}
		return b
	case a > 0:
		return a
	case b > 0:
		return b
	default:
		return 0
	}
}

func buildUserSpeedLimits(node *panel.NodeInfo, users []panel.UserInfo, cfg conf.RuntimeConfig) map[string]int {
	nodeLimit := nodeSpeedLimitMbps(node)
	out := make(map[string]int)
	for _, user := range users {
		name := credentialValue(user, cfg.UserNameSource)
		password := credentialValue(user, cfg.PasswordSource)
		if name == "" || password == "" {
			continue
		}
		limit := effectiveSpeedLimitMbps(nodeLimit, user.SpeedLimit)
		if limit <= 0 {
			continue
		}
		if existing, ok := out[name]; ok {
			out[name] = minPositiveInt(existing, limit)
		} else {
			out[name] = limit
		}
	}
	return out
}

type speedLimitCoordinator struct {
	mu     sync.Mutex
	byPath map[string]map[int]map[string]int
	hashes map[string]string
}

func newSpeedLimitCoordinator() *speedLimitCoordinator {
	return &speedLimitCoordinator{
		byPath: make(map[string]map[int]map[string]int),
		hashes: make(map[string]string),
	}
}

var defaultSpeedLimitCoordinator = newSpeedLimitCoordinator()

func (c *speedLimitCoordinator) update(path string, nodeID int, limits map[string]int) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.byPath[path] == nil {
		c.byPath[path] = make(map[int]map[string]int)
	}
	c.byPath[path][nodeID] = cloneSpeedLimitMap(limits)
	return c.writeMergedLocked(path)
}

func (c *speedLimitCoordinator) remove(path string, nodeID int) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	nodes := c.byPath[path]
	if nodes == nil {
		return nil
	}
	if _, exists := nodes[nodeID]; !exists {
		return nil
	}
	delete(nodes, nodeID)
	_, err := c.writeMergedLocked(path)
	if len(nodes) == 0 {
		delete(c.byPath, path)
	}
	return err
}

func (c *speedLimitCoordinator) writeMergedLocked(path string) (bool, error) {
	merged := make(map[string]int)
	for _, nodeLimits := range c.byPath[path] {
		for name, limit := range nodeLimits {
			if limit <= 0 {
				continue
			}
			if existing, ok := merged[name]; ok {
				merged[name] = minPositiveInt(existing, limit)
			} else {
				merged[name] = limit
			}
		}
	}

	body, err := json.MarshalIndent(mitaSpeedLimitConfig{Users: merged}, "", "  ")
	if err != nil {
		return false, err
	}
	body = append(body, '\n')
	hash := fmt.Sprintf("%x", sha256.Sum256(body))
	if hash == c.hashes[path] {
		if _, err := os.Stat(path); err == nil {
			return false, nil
		}
	}

	if err := writeFileAtomic(path, body, 0644); err != nil {
		return false, err
	}
	c.hashes[path] = hash
	return true, nil
}

func writeFileAtomic(path string, body []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("create directory %s failed: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".v2mieru-speed-limits-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file failed: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(body); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file failed: %w", err)
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp file failed: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file failed: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("rename temp file failed: %w", err)
	}
	cleanup = false
	return nil
}

func cloneSpeedLimitMap(in map[string]int) map[string]int {
	out := make(map[string]int, len(in))
	for k, v := range in {
		if v > 0 {
			out[k] = v
		}
	}
	return out
}

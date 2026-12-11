package runtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/ssw-cloud/v2mieru/internal/conf"
	panel "github.com/ssw-cloud/v2mieru/internal/panel"
)

func TestBuildUserSpeedLimits(t *testing.T) {
	node := &panel.NodeInfo{
		Id:         1,
		ServerPort: 443,
		SpeedLimit: 200,
	}
	users := []panel.UserInfo{
		{Id: 1, Uuid: "u1", SpeedLimit: 50},
		{Id: 2, Uuid: "u2", SpeedLimit: 500},
		{Id: 3, Uuid: "u3", SpeedLimit: 0},
		{Id: 4, Uuid: "", SpeedLimit: 10},
	}
	limits := buildUserSpeedLimits(node, users, conf.RuntimeConfig{
		UserNameSource: "uuid",
		PasswordSource: "uuid",
	})
	if limits["u1"] != 50 {
		t.Fatalf("u1 limit = %d, want 50", limits["u1"])
	}
	if limits["u2"] != 200 {
		t.Fatalf("u2 limit = %d, want 200 (capped by node limit)", limits["u2"])
	}
	if limits["u3"] != 200 {
		t.Fatalf("u3 limit = %d, want 200 (fallback to node limit)", limits["u3"])
	}
	if len(limits) != 3 {
		t.Fatalf("len(limits) = %d, want 3", len(limits))
	}

	nodeNoLimit := &panel.NodeInfo{
		Id:         2,
		ServerPort: 443,
		BaseConfig: panel.BaseConfig{SpeedLimit: 0},
	}
	limits2 := buildUserSpeedLimits(nodeNoLimit, []panel.UserInfo{
		{Id: 1, Uuid: "u1", SpeedLimit: 80},
		{Id: 2, Uuid: "u2", SpeedLimit: 0},
		{Id: 3, Uuid: "u3", SpeedLimit: -10},
	}, conf.RuntimeConfig{
		UserNameSource: "uuid",
		PasswordSource: "uuid",
	})
	if limits2["u1"] != 80 {
		t.Fatalf("u1 limit = %d, want 80", limits2["u1"])
	}
	if _, ok := limits2["u2"]; ok {
		t.Fatalf("u2 should be unlimited, got %d", limits2["u2"])
	}
	if _, ok := limits2["u3"]; ok {
		t.Fatalf("u3 should be unlimited, got %d", limits2["u3"])
	}
}

func TestSpeedLimitCoordinatorMultiNodeMergeAndRemove(t *testing.T) {
	coord := newSpeedLimitCoordinator()
	path := filepath.Join(t.TempDir(), "v2mieru-speed-limits.json")

	changed, err := coord.update(path, 1, map[string]int{"u1": 100, "u2": 50})
	if err != nil || !changed {
		t.Fatalf("first update = (%v, %v), want (true, nil)", changed, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0644 {
		t.Fatalf("file perm = %o, want 0644", perm)
	}

	// Idempotent update with identical limits should report changed=false.
	changed, err = coord.update(path, 1, map[string]int{"u1": 100, "u2": 50})
	if err != nil || changed {
		t.Fatalf("duplicate update = (%v, %v), want (false, nil)", changed, err)
	}

	// Second node lowers u1 to 40 and adds u3=80.
	changed, err = coord.update(path, 2, map[string]int{"u1": 40, "u3": 80})
	if err != nil || !changed {
		t.Fatalf("second node update = (%v, %v), want (true, nil)", changed, err)
	}
	got := readSpeedLimitFile(t, path)
	if got.Users["u1"] != 40 || got.Users["u2"] != 50 || got.Users["u3"] != 80 {
		t.Fatalf("merged limits = %+v", got.Users)
	}

	// Removing node 2 restores u1 to 100 and removes u3.
	if err := coord.remove(path, 2); err != nil {
		t.Fatal(err)
	}
	got = readSpeedLimitFile(t, path)
	if got.Users["u1"] != 100 || got.Users["u2"] != 50 || len(got.Users) != 2 {
		t.Fatalf("after removing node 2 limits = %+v", got.Users)
	}

	// Removing last node clears all limits.
	if err := coord.remove(path, 1); err != nil {
		t.Fatal(err)
	}
	got = readSpeedLimitFile(t, path)
	if len(got.Users) != 0 {
		t.Fatalf("after removing all nodes limits = %+v", got.Users)
	}
}

func TestMitaUpdateUsersSyncsSpeedLimitWithoutConfigChange(t *testing.T) {
	tmpDir := t.TempDir()
	mitaStub := filepath.Join(tmpDir, "mita-stub.sh")
	callsLog := filepath.Join(tmpDir, "calls.log")
	script := "#!/bin/sh\necho \"$@\" >> " + callsLog + "\n"
	if err := os.WriteFile(mitaStub, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}

	speedLimitPath := filepath.Join(tmpDir, "v2mieru-speed-limits.json")
	server := NewMita(&panel.NodeInfo{
		Id:         9,
		ServerPort: 443,
	}, []panel.UserInfo{
		{Id: 1, Uuid: "user-a", SpeedLimit: 50},
	}, nil, conf.RuntimeConfig{
		MitaPath:       mitaStub,
		WorkingDir:     tmpDir,
		SpeedLimitPath: speedLimitPath,
		Protocol:       "TCP",
		UserNameSource: "uuid",
		PasswordSource: "uuid",
		ManageMita:     false,
	})
	server.speedLimits = newSpeedLimitCoordinator()

	if err := server.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := readSpeedLimitFile(t, speedLimitPath)
	if got.Users["user-a"] != 50 {
		t.Fatalf("initial limit = %d, want 50", got.Users["user-a"])
	}

	// Update ONLY speed limit from 50 -> 120. server_config.json hash does not change,
	// so mita apply config should NOT run again, but speed limits file MUST update.
	updated := []panel.UserInfo{
		{Id: 1, Uuid: "user-a", SpeedLimit: 120},
	}
	if err := server.UpdateUsers(nil, nil, updated, updated); err != nil {
		t.Fatal(err)
	}
	got = readSpeedLimitFile(t, speedLimitPath)
	if got.Users["user-a"] != 120 {
		t.Fatalf("updated limit = %d, want 120", got.Users["user-a"])
	}

	callsBytes, err := os.ReadFile(callsLog)
	if err != nil {
		t.Fatal(err)
	}
	// Only 1 `apply config` call from Start, 0 extra apply calls for speed-limit-only update.
	calls := string(callsBytes)
	if want := "apply config " + server.configPath + "\n"; calls != want {
		t.Fatalf("mita calls = %q, want %q", calls, want)
	}

	// Lift limit to 0 (unlimited).
	unlimited := []panel.UserInfo{
		{Id: 1, Uuid: "user-a", SpeedLimit: 0},
	}
	if err := server.UpdateUsers(nil, nil, unlimited, unlimited); err != nil {
		t.Fatal(err)
	}
	got = readSpeedLimitFile(t, speedLimitPath)
	if len(got.Users) != 0 {
		t.Fatalf("expected empty limits after lifting limit, got %+v", got.Users)
	}
}

func readSpeedLimitFile(t *testing.T, path string) mitaSpeedLimitConfig {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read speed limit file failed: %v", err)
	}
	var cfg mitaSpeedLimitConfig
	if err := json.Unmarshal(body, &cfg); err != nil {
		t.Fatalf("unmarshal speed limit file failed: %v", err)
	}
	return cfg
}

package runtime

import (
	"encoding/json"
	"testing"

	"github.com/ssw-cloud/v2mieru/internal/conf"
	panel "github.com/ssw-cloud/v2mieru/internal/panel"
)

func TestBuildMitaConfigDefaultsDNSPreferIPv4(t *testing.T) {
	cfg, err := buildMitaConfig(&panel.NodeInfo{
		ServerPort: 443,
	}, nil, conf.RuntimeConfig{
		Protocol: "TCP",
	})
	if err != nil {
		t.Fatal(err)
	}

	var dns map[string]string
	if err := json.Unmarshal(cfg.DNS, &dns); err != nil {
		t.Fatal(err)
	}
	if got := dns["dualStack"]; got != "PREFER_IPv4" {
		t.Fatalf("dualStack = %q, want PREFER_IPv4", got)
	}
}

func TestBuildMitaConfigKeepsPanelDNS(t *testing.T) {
	panelDNS := json.RawMessage(`{"dualStack":"ONLY_IPv6","hosts":{"example.com":"2001:db8::1"}}`)
	cfg, err := buildMitaConfig(&panel.NodeInfo{
		ServerPort: 443,
		MieruSettings: panel.MieruSettings{
			DNS: &panelDNS,
		},
	}, nil, conf.RuntimeConfig{
		Protocol: "TCP",
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(cfg.DNS) != string(panelDNS) {
		t.Fatalf("DNS = %s, want %s", cfg.DNS, panelDNS)
	}
}

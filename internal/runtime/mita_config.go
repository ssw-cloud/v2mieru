package runtime

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/ssw-cloud/v2mieru/internal/conf"
	panel "github.com/ssw-cloud/v2mieru/internal/panel"
)

var defaultMitaDNS = json.RawMessage(`{"dualStack":"PREFER_IPv4"}`)

type mitaConfig struct {
	PortBindings     []mitaPortBinding `json:"portBindings"`
	Users            []mitaUser        `json:"users"`
	AdvancedSettings *mitaAdvanced     `json:"advancedSettings,omitempty"`
	LoggingLevel     string            `json:"loggingLevel,omitempty"`
	MTU              int               `json:"mtu,omitempty"`
	Egress           json.RawMessage   `json:"egress,omitempty"`
	DNS              json.RawMessage   `json:"dns,omitempty"`
	TrafficPattern   json.RawMessage   `json:"trafficPattern,omitempty"`
}

type mitaPortBinding struct {
	Port      int    `json:"port,omitempty"`
	PortRange string `json:"portRange,omitempty"`
	Protocol  string `json:"protocol"`
}

type mitaUser struct {
	Name            string      `json:"name"`
	Password        string      `json:"password"`
	AllowPrivateIP  bool        `json:"allowPrivateIP,omitempty"`
	AllowLoopbackIP bool        `json:"allowLoopbackIP,omitempty"`
	Quotas          []mitaQuota `json:"quotas,omitempty"`
}

type mitaQuota struct {
	Days      int `json:"days"`
	Megabytes int `json:"megabytes"`
}

type mitaAdvanced struct {
	UserHintIsMandatory *bool `json:"userHintIsMandatory,omitempty"`
}

func buildMitaConfig(node *panel.NodeInfo, users []panel.UserInfo, cfg conf.RuntimeConfig) (*mitaConfig, error) {
	bindings, err := buildPortBindings(node, cfg)
	if err != nil {
		return nil, err
	}
	mc := &mitaConfig{
		PortBindings: bindings,
		Users:        make([]mitaUser, 0, len(users)),
		LoggingLevel: firstNonEmpty(node.MieruSettings.LoggingLevel, cfg.LoggingLevel),
		MTU:          firstNonZero(node.MieruSettings.MTU, cfg.MTU),
	}
	for _, user := range users {
		name := credentialValue(user, cfg.UserNameSource)
		password := credentialValue(user, cfg.PasswordSource)
		if name == "" || password == "" {
			continue
		}
		mc.Users = append(mc.Users, mitaUser{
			Name:            name,
			Password:        password,
			AllowPrivateIP:  boolValue(node.MieruSettings.AllowPrivateIP, cfg.AllowPrivateIP),
			AllowLoopbackIP: boolValue(node.MieruSettings.AllowLoopbackIP, cfg.AllowLoopbackIP),
		})
	}
	userHint := cfg.UserHint
	if node.MieruSettings.UserHintIsMandatory != nil {
		userHint = *node.MieruSettings.UserHintIsMandatory
	}
	mc.AdvancedSettings = &mitaAdvanced{UserHintIsMandatory: &userHint}
	if node.MieruSettings.Egress != nil {
		mc.Egress = *node.MieruSettings.Egress
	}
	if node.MieruSettings.DNS != nil {
		mc.DNS = *node.MieruSettings.DNS
	} else {
		mc.DNS = defaultMitaDNS
	}
	if node.MieruSettings.TrafficPattern != nil {
		mc.TrafficPattern = *node.MieruSettings.TrafficPattern
	}
	return mc, nil
}

func buildPortBindings(node *panel.NodeInfo, cfg conf.RuntimeConfig) ([]mitaPortBinding, error) {
	if len(node.MieruSettings.PortBindings) > 0 {
		out := make([]mitaPortBinding, 0, len(node.MieruSettings.PortBindings))
		for _, binding := range node.MieruSettings.PortBindings {
			protocol := firstNonEmpty(binding.Protocol, node.MieruSettings.Protocol, cfg.Protocol)
			out = append(out, mitaPortBinding{
				Port:      binding.Port,
				PortRange: binding.PortRange,
				Protocol:  strings.ToUpper(protocol),
			})
		}
		return out, nil
	}
	portRange, ok := node.Port.(string)
	if ok && strings.Contains(portRange, "-") {
		return []mitaPortBinding{{
			PortRange: strings.TrimSpace(portRange),
			Protocol:  strings.ToUpper(firstNonEmpty(node.MieruSettings.Protocol, cfg.Protocol)),
		}}, nil
	}
	if node.ServerPort <= 0 {
		return nil, fmt.Errorf("server port is required")
	}
	return []mitaPortBinding{{
		Port:     node.ServerPort,
		Protocol: strings.ToUpper(firstNonEmpty(node.MieruSettings.Protocol, cfg.Protocol)),
	}}, nil
}

func credentialValue(user panel.UserInfo, source string) string {
	switch source {
	case "id":
		return strconv.Itoa(user.Id)
	case "email":
		if user.Email != "" {
			return user.Email
		}
		return user.Uuid
	default:
		return user.Uuid
	}
}

func boolValue(panelValue *bool, fallback bool) bool {
	if panelValue != nil {
		return *panelValue
	}
	return fallback
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			return value
		}
	}
	return ""
}

func firstNonZero(values ...int) int {
	for _, value := range values {
		if value != 0 {
			return value
		}
	}
	return 0
}

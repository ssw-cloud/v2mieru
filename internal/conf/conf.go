package conf

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/viper"
)

const (
	DefaultNodeRetryCount = 1
	DefaultNodeTimeout    = 15
	DefaultSpeedLimitPath = "/etc/mita/v2mieru-speed-limits.json"
)

type Conf struct {
	LogConfig     LogConfig     `mapstructure:"Log"`
	RuntimeConfig RuntimeConfig `mapstructure:"Runtime"`
	NodeConfigs   []NodeConfig  `mapstructure:"Nodes"`
}

type LogConfig struct {
	Level  string `mapstructure:"Level"`
	Output string `mapstructure:"Output"`
}

type RuntimeConfig struct {
	MitaPath        string `mapstructure:"MitaPath"`
	MitaService     string `mapstructure:"MitaService"`
	WorkingDir      string `mapstructure:"WorkingDir"`
	SpeedLimitPath  string `mapstructure:"SpeedLimitPath"`
	LoggingLevel    string `mapstructure:"LoggingLevel"`
	MTU             int    `mapstructure:"MTU"`
	Protocol        string `mapstructure:"Protocol"`
	UserNameSource  string `mapstructure:"UserNameSource"`
	PasswordSource  string `mapstructure:"PasswordSource"`
	AllowPrivateIP  bool   `mapstructure:"AllowPrivateIP"`
	AllowLoopbackIP bool   `mapstructure:"AllowLoopbackIP"`
	UserHint        bool   `mapstructure:"UserHint"`
	ManageMita      bool   `mapstructure:"ManageMita"`
}

type NodeConfig struct {
	APIHost    string `mapstructure:"ApiHost"`
	NodeID     int    `mapstructure:"NodeID"`
	Key        string `mapstructure:"ApiKey"`
	Timeout    int    `mapstructure:"Timeout"`
	RetryCount *int   `mapstructure:"RetryCount"`
}

func New() *Conf {
	return &Conf{
		LogConfig: LogConfig{
			Level: "info",
		},
		RuntimeConfig: RuntimeConfig{
			MitaPath:       "mita",
			MitaService:    "mita",
			WorkingDir:     "/var/lib/v2mieru",
			SpeedLimitPath: DefaultSpeedLimitPath,
			LoggingLevel:   "INFO",
			MTU:            1400,
			Protocol:       "TCP",
			UserNameSource: "uuid",
			PasswordSource: "uuid",
			UserHint:       true,
			ManageMita:     true,
		},
	}
}

func (c *Conf) LoadFromPath(filePath string) error {
	if _, err := os.Stat(filePath); err != nil {
		return fmt.Errorf("open config file error: %w", err)
	}

	v := viper.New()
	v.SetConfigFile(filePath)
	if err := v.ReadInConfig(); err != nil {
		return fmt.Errorf("read config file error: %w", err)
	}
	if err := v.Unmarshal(c); err != nil {
		return fmt.Errorf("unmarshal config error: %w", err)
	}
	for i := range c.NodeConfigs {
		if c.NodeConfigs[i].RetryCount == nil {
			c.NodeConfigs[i].RetryCount = intPtr(DefaultNodeRetryCount)
		}
	}
	c.RuntimeConfig.normalize()
	return nil
}

func intPtr(v int) *int {
	return &v
}

func (c *RuntimeConfig) normalize() {
	if strings.TrimSpace(c.MitaPath) == "" {
		c.MitaPath = "mita"
	}
	c.MitaService = strings.TrimSpace(c.MitaService)
	if c.MitaService == "" {
		c.MitaService = "mita"
	}
	if strings.TrimSpace(c.WorkingDir) == "" {
		c.WorkingDir = "/var/lib/v2mieru"
	}
	c.SpeedLimitPath = strings.TrimSpace(c.SpeedLimitPath)
	if c.SpeedLimitPath == "" {
		c.SpeedLimitPath = DefaultSpeedLimitPath
	}
	c.LoggingLevel = strings.ToUpper(strings.TrimSpace(c.LoggingLevel))
	if c.LoggingLevel == "" {
		c.LoggingLevel = "INFO"
	}
	if c.MTU == 0 {
		c.MTU = 1400
	}
	c.Protocol = strings.ToUpper(strings.TrimSpace(c.Protocol))
	if c.Protocol == "" {
		c.Protocol = "TCP"
	}
	c.UserNameSource = normalizeCredentialSource(c.UserNameSource, "uuid")
	c.PasswordSource = normalizeCredentialSource(c.PasswordSource, "uuid")
}

func normalizeCredentialSource(value, fallback string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "id", "uuid", "email":
		return strings.ToLower(strings.TrimSpace(value))
	default:
		return fallback
	}
}

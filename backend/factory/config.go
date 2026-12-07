/*

 * WebUi Configuration Factory

 */

package factory

import (
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/asaskevich/govalidator"
	"github.com/google/uuid"

	"github.com/free5gc/util/nfheartbeat"
	"github.com/free5gc/webconsole/backend/logger"
)

const (
	WebuiDefaultTLSKeyLogPath      = "./log/webuisslkey.log"
	WebuiDefaultCertPemPath        = "./cert/webui.pem"
	WebuiDefaultPrivateKeyPath     = "./cert/webui.key"
	WebuiDefaultConfigPath         = "./config/webuicfg.yaml"
	WebuiDefaultNfInstanceIdEnvVar = "WEBUI_NF_INSTANCE_ID"
)

type Config struct {
	Info          *Info          `yaml:"info" valid:"required"`
	Configuration *Configuration `yaml:"configuration" valid:"required"`
	Logger        *Logger        `yaml:"logger" valid:"required"`
	sync.RWMutex
}

func (c *Config) Validate() (bool, error) {
	if configuration := c.Configuration; configuration != nil {
		if result, err := configuration.validate(); err != nil {
			return result, err
		}
	}

	result, err := govalidator.ValidateStruct(c)
	return result, appendInvalid(err)
}

type Info struct {
	Version     string `yaml:"version,omitempty" valid:"required,in(1.0.3)"`
	Description string `yaml:"description,omitempty" valid:"type(string)"`
}

type Configuration struct {
	NfInstanceId string     `yaml:"nfInstanceId,omitempty" valid:"optional,uuidv4"`
	WebServer    *WebServer `yaml:"webServer,omitempty" valid:"optional"`
	Db           *DbConfig  `yaml:"db,omitempty" valid:"optional"`
	// Deprecated: use Db. Still accepted for one release; see validate().
	Mongodb       *Mongodb       `yaml:"mongodb,omitempty" valid:"optional"`
	NrfUri        string         `yaml:"nrfUri" valid:"required"`
	NrfCertPem    string         `yaml:"nrfCertPem,omitempty" valid:"optional"`
	BillingServer *BillingServer `yaml:"billingServer,omitempty" valid:"required"`
	// NfHeartBeatTimer is the fallback heartbeat interval in seconds, from 1 to
	// 3600 as the NRF accepts. The interval the NRF assigns always wins.
	NfHeartBeatTimer int32 `yaml:"nfHeartBeatTimer,omitempty" valid:"optional,range(1|3600)"`
}

// DbConfig selects and configures the database (configuration.db).
type DbConfig struct {
	Type       string      `yaml:"type" valid:"required,in(mongodb|postgresql)"`
	Mongodb    *Mongodb    `yaml:"mongodb,omitempty" valid:"optional"`
	Postgresql *Postgresql `yaml:"postgresql,omitempty" valid:"optional"`
}

// Postgresql is configuration.db.postgresql.
type Postgresql struct {
	// Url is the connection URL, e.g. postgresql://user:pass@host:5432/free5gc.
	// Its search_path holds the policy tables shared with PCF and CHF.
	Url string `yaml:"url" valid:"required"`
	// UdrSchema is the schema of UDR's tables (UDR's db.postgresql.schema);
	// default "udr".
	UdrSchema string `yaml:"udrSchema,omitempty" valid:"optional"`
	// EnsureIndexes creates webconsole's indexes, like PCF's and CHF's option.
	EnsureIndexes bool `yaml:"ensureIndexes,omitempty" valid:"optional"`
}

func (c *Configuration) validate() (bool, error) {
	if c.NfInstanceId == "" {
		c.NfInstanceId = uuid.New().String()
	}

	// Errors are returned as govalidator.Errors, like the struct validation
	// below, because ReadConfig lists them one by one. Only the block in use
	// is validated: the deprecated one is cleared once Db is chosen, so a
	// leftover, incomplete configuration.mongodb cannot stop the start.
	switch {
	case c.Db != nil:
		if c.Mongodb != nil {
			logger.CfgLog.Warnln("configuration.mongodb is deprecated and ignored " +
				"because configuration.db is set")
		}
		if c.Db.Type == "mongodb" && c.Db.Mongodb == nil {
			return false, govalidator.Errors{errors.New("db.mongodb is required when db.type is mongodb")}
		}
		if c.Db.Type == "postgresql" && c.Db.Postgresql == nil {
			return false, govalidator.Errors{errors.New("db.postgresql is required when db.type is postgresql")}
		}
	case c.Mongodb != nil:
		logger.CfgLog.Warnln("configuration.mongodb is deprecated, use configuration.db " +
			"(type: mongodb, mongodb: {name, url})")
		c.Db = &DbConfig{Type: "mongodb", Mongodb: c.Mongodb}
	default:
		return false, govalidator.Errors{errors.New("configuration.db is required")}
	}
	c.Mongodb = nil

	result, err := govalidator.ValidateStruct(c)
	return result, appendInvalid(err)
}

type Logger struct {
	Enable       bool   `yaml:"enable" valid:"type(bool)"`
	Level        string `yaml:"level" valid:"required,in(trace|debug|info|warn|error|fatal|panic)"`
	ReportCaller bool   `yaml:"reportCaller" valid:"type(bool)"`
}

type WebServer struct {
	Scheme string `yaml:"scheme" valid:"required"`
	IP     string `yaml:"ipv4Address,omitempty"`
	PORT   string `yaml:"port" valid:"required"`
}

type Cert struct {
	Pem string `yaml:"pem,omitempty" valid:"type(string),minstringlength(1),required"`
	Key string `yaml:"key,omitempty" valid:"type(string),minstringlength(1),required"`
}

type PortRange struct {
	Start int `yaml:"start,omitempty" valid:"required" json:"start"`
	End   int `yaml:"end,omitempty" valid:"required" json:"end"`
}

type BillingServer struct {
	Enable     bool      `yaml:"enable,omitempty" valid:"required,type(bool)"`
	HostIPv4   string    `yaml:"hostIPv4,omitempty" valid:"required,host"`
	ListenPort int       `yaml:"listenPort,omitempty" valid:"required,port"`
	PortRange  PortRange `yaml:"portRange,omitempty" valid:"required"`
	BastPath   string    `yaml:"basePath,omitempty" valid:"type(string),required"`
	Cert       *Cert     `yaml:"cert,omitempty" valid:"optional"`
	Port       int       `yaml:"port,omitempty" valid:"optional,port"`
}

type Mongodb struct {
	Name string `yaml:"name" valid:"required"`
	Url  string `yaml:"url"  valid:"required"`
}

func appendInvalid(err error) error {
	var errs govalidator.Errors

	if err == nil {
		return nil
	}

	es := err.(govalidator.Errors).Errors()
	for _, e := range es {
		errs = append(errs, fmt.Errorf("invalid %w", e))
	}

	return error(errs)
}

func (c *Config) SetLogEnable(enable bool) {
	c.Lock()
	defer c.Unlock()

	if c.Logger == nil {
		logger.CfgLog.Warnf("Logger should not be nil")
		c.Logger = &Logger{
			Enable: enable,
			Level:  "info",
		}
	} else {
		c.Logger.Enable = enable
	}
}

func (c *Config) SetLogLevel(level string) {
	c.Lock()
	defer c.Unlock()

	if c.Logger == nil {
		logger.CfgLog.Warnf("Logger should not be nil")
		c.Logger = &Logger{
			Level: level,
		}
	} else {
		c.Logger.Level = level
	}
}

func (c *Config) SetLogReportCaller(reportCaller bool) {
	c.Lock()
	defer c.Unlock()

	if c.Logger == nil {
		logger.CfgLog.Warnf("Logger should not be nil")
		c.Logger = &Logger{
			Level:        "info",
			ReportCaller: reportCaller,
		}
	} else {
		c.Logger.ReportCaller = reportCaller
	}
}

func (c *Config) GetLogEnable() bool {
	c.RLock()
	defer c.RUnlock()
	if c.Logger == nil {
		logger.CfgLog.Warnf("Logger should not be nil")
		return false
	}
	return c.Logger.Enable
}

func (c *Config) GetLogLevel() string {
	c.RLock()
	defer c.RUnlock()
	if c.Logger == nil {
		logger.CfgLog.Warnf("Logger should not be nil")
		return "info"
	}
	return c.Logger.Level
}

func (c *Config) GetLogReportCaller() bool {
	c.RLock()
	defer c.RUnlock()
	if c.Logger == nil {
		logger.CfgLog.Warnf("Logger should not be nil")
		return false
	}
	return c.Logger.ReportCaller
}

// GetNfHeartBeatTimer returns the fallback heartbeat interval in seconds.
func (c *Config) GetNfHeartBeatTimer() int32 {
	c.RLock()
	defer c.RUnlock()

	if c.Configuration != nil && c.Configuration.NfHeartBeatTimer > 0 {
		return c.Configuration.NfHeartBeatTimer
	}
	return nfheartbeat.DefaultTimer
}

func (c *Config) GetNfInstanceId() string {
	c.RLock()
	defer c.RUnlock()

	var nfInstanceId string

	logger.CfgLog.Debugf("Fetching nfInstanceId from env var \"%s\"", WebuiDefaultNfInstanceIdEnvVar)

	if nfInstanceId = os.Getenv(WebuiDefaultNfInstanceIdEnvVar); nfInstanceId == "" {
		logger.CfgLog.Debugf("No value found for \"%s\" env, fallback on config nfInstanceId : %s",
			WebuiDefaultNfInstanceIdEnvVar, c.Configuration.NfInstanceId)
		return c.Configuration.NfInstanceId
	}

	if err := uuid.Validate(nfInstanceId); err != nil {
		logger.CfgLog.Errorf("Env var \"%s\" is not a valid uuid, "+
			"fallback on configuration nfInstanceId : %s", WebuiDefaultNfInstanceIdEnvVar, c.Configuration.NfInstanceId)
		return c.Configuration.NfInstanceId
	}

	logger.CfgLog.Debugf("nfInstanceId from %s : %s", WebuiDefaultNfInstanceIdEnvVar, nfInstanceId)

	return nfInstanceId
}

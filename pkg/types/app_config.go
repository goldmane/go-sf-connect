package types

import (
	"os"

	error_handling "github.com/goldmane/go-sf-connect/pkg/util/errors"
	"github.com/joho/godotenv"
	"gopkg.in/yaml.v3"
)

type ConfigSyncObjectField struct {
	Name string `yaml:"name"`
}

type ConfigSyncObject struct {
	Name   string `yaml:"name"`
	Fields []ConfigSyncObjectField
}

func (c ConfigSyncObject) FieldNamesAsStringArray() []string {
	ret := make([]string, 0)
	for _, v := range c.Fields {
		ret = append(ret, v.Name)
	}
	return ret
}

type ConfigSync struct {
	Simulated bool   `yaml:"simulated"`
	Schema    string `yaml:"schema"`
	Objects   []ConfigSyncObject
}

// type LoggingDefinition struct {
// }

type AppConfig struct {
	Settings struct {
		LogLevel    string `yaml:"log_level"`
		SyncEnabled bool   `yaml:"sync_enabled"`
	}
	Logging    []map[string]string `yaml:"logging"`
	Salesforce struct {
		Domain       string `yaml:"domain"`
		ClientId     string `yaml:"client_id"`
		ClientSecret string `yaml:"client_secret"`
	}
	Database struct {
		Host     string `yaml:"host"`
		Port     uint   `yaml:"port"`
		User     string `yaml:"user"`
		Password string `yaml:"password"`
		DB       string `yaml:"db"`
		SslMode  string `yaml:"sslmode"`
	}
	Sync ConfigSync
}

func NewAppConfig(configFilePath string) (*AppConfig, error) {
	c := &AppConfig{}

	f, err := os.ReadFile(configFilePath)
	error_handling.Check("Error reading config file", err)

	// exmpand the env vars
	godotenv.Load()
	expanded := os.ExpandEnv(string(f))
	expanded_bytes := []byte(expanded)

	err = yaml.Unmarshal(expanded_bytes, c)
	error_handling.Check("Error unmarshaling the config data", err)

	return c, nil
}

package util

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"

	error_handling "github.com/goldmane/go-sf-connect/pkg/util/errors"
	"github.com/sirupsen/logrus"
)

var (
	config          SplunkConfig
	logger_instance *logrus.Logger
	http_client     *http.Client

	auth_header_string string
)

// to store the relevant pieces from the config
type SplunkConfig struct {
	EndpointUrl  string // as endpoint
	Token        string // as token
	LoggingLevel string // as log_level
}

type SplunkLogger struct{} // empty for typedef

func (g *SplunkLogger) Setup(config_map map[string]string) (*logrus.Logger, error) {
	config = SplunkConfig{}
	// get the endpoint
	if v, ok := config_map["endpoint"]; ok {
		config.EndpointUrl = v
	} else {
		return nil, fmt.Errorf("Splunk type requires 'endpoint' value.")
	}
	// get the token
	if v, ok := config_map["token"]; ok {
		config.Token = v
		auth_header_string = fmt.Sprintf("Splunk %s", config.Token)
	} else {
		return nil, fmt.Errorf("Splunk type requires 'token' value.")
	}
	// get the log_level (optional)
	if v, ok := config_map["log_level"]; ok {
		config.Token = v
	}

	// set up the logger
	logger_instance = logrus.New()
	// logger_instance.SetFormatter(&logrus.JSONFormatter{})
	// logger_instance.SetFormatter(new(EventFormatter))
	logger_instance.SetFormatter(g)
	logger_instance.Out = g

	// set up the client for the HEC calls
	http_client = &http.Client{}
	return logger_instance, nil
}

type SplunkEvent struct {
	Timestamp int64                  `json:"time"`
	Event     map[string]interface{} `json:"event"`
}

func (g *SplunkLogger) Format(entry *logrus.Entry) ([]byte, error) {
	e := &SplunkEvent{}
	e.Timestamp = entry.Time.UnixMilli()
	e.Event = make(map[string]interface{})
	e.Event["Message"] = entry.Message

	for k, v := range entry.Data {
		e.Event[k] = v
	}

	serialized, err := json.Marshal(e)
	if err != nil {
		return nil, fmt.Errorf("Failed to marshal fields to JSON, %w", err)
	}
	return append(serialized, '\n'), nil
}

func (w *SplunkLogger) Write(p []byte) (n int, err error) {
	request_buffer := bytes.NewBuffer(p)
	logrus.Info(string(p))

	url := config.EndpointUrl
	req, err := http.NewRequest("POST", url, request_buffer)
	error_handling.Check("Error setting up Splunk request", err)

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", auth_header_string)

	response, err := http_client.Do(req)
	error_handling.Check("Error with Splunk request", err)
	defer response.Body.Close()

	if response.StatusCode != 200 {
		logrus.Debugf("Splunk issue: %d", response.StatusCode)
	}

	return len(p), nil
}

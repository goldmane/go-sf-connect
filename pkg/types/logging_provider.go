package types

import "github.com/sirupsen/logrus"

type LoggingProvider interface {
	Setup(c map[string]string) (*logrus.Logger, error)
	Format(entry *logrus.Entry) ([]byte, error)
	Write(p []byte) (n int, err error)
}

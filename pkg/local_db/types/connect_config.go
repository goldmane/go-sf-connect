package local_db

type ConnectConfig struct {
	version string
}

func (c ConnectConfig) TableName() string {
	return "connect_config"
}

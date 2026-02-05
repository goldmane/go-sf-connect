package local_db

import "time"

type ConnectJob struct {
	JobId             uint      `gorm:"column:job_id;primaryKey"`
	ObjectName        string    `gorm:"column:object_name"`
	StartedTimestamp  time.Time `gorm:"column:started_timestamp"`
	ModifiedTimestamp time.Time `gorm:"column:modified_timestamp"`
	Status            string    `gorm:"column:status"`
}

func (c ConnectJob) TableName() string {
	return "connect_job"
}

func NewConnectJob(objectName string) *ConnectJob {
	start_time := time.Now()
	return &ConnectJob{
		ObjectName:        objectName,
		Status:            "New",
		StartedTimestamp:  start_time,
		ModifiedTimestamp: start_time,
	}
}

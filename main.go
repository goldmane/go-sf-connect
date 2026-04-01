package main

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	local_db_types "github.com/goldmane/go-sf-connect/pkg/local_db/types"
	"github.com/goldmane/go-sf-connect/pkg/salesforce"
	"github.com/goldmane/go-sf-connect/pkg/types"
	"github.com/goldmane/go-sf-connect/pkg/util"
	date_helpers "github.com/goldmane/go-sf-connect/pkg/util/dates"
	error_handling "github.com/goldmane/go-sf-connect/pkg/util/errors"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	log "github.com/sirupsen/logrus"
)

type JobStatus int

const (
	COMPLETED      JobStatus = iota //0
	UploadComplete                  // 1
)

type SalesforceSobjectBase struct {
	Id               string    `gorm:"primaryKey;column:id"`
	Name             string    `gorm:"column:name"`
	CreatedDate      time.Time `gorm:"column:createddate"`
	CreatedById      string    `gorm:"column:createdbyid"`
	LastModifiedDate time.Time `gorm:"column:lastmodifieddate"`
	LastModifiedById string    `gorm:"column:lastmodifiedbyid"`
	SystemModstamp   time.Time `gorm:"column:systemmodstamp"`
	RecordTypeId     string    `gorm:"column:recordtypeid"`

	LocalModTimestamp time.Time `gorm:"column:localmodtimestamp"`
}

func SfAccessToken() string {
	return os.Getenv("SF_ACCESS_TOKEN")
}

var (
	app_config *types.AppConfig
	sfClient   *salesforce.SalesforceClient
)

func main() {
	log.SetLevel(log.TraceLevel)

	// load the config file
	ac, err := types.NewAppConfig("./config.yml")
	error_handling.Check("Error creating config object", err)
	app_config = ac

	var logger *log.Logger

	if len(app_config.Logging) > 0 {
		// loop through the logging section
		for _, v := range app_config.Logging {
			// there shouldbe a type
			if type_val, ok := v["type"]; ok {
				if type_val == "splunk" {
					splunk_logger := &util.SplunkLogger{}
					logger, err = splunk_logger.Setup(v)
					error_handling.Check("Error setting up logging provider", err)
					logger.Info("Splunk logger created")
				}
			} else {
				logger.Errorln("Logging providers should have a type defined.")
			}
		}
	} else {
		logger.Infoln("No additional logging providers to set up.")
	}

	// return

	// set up the SF client
	sfClient = salesforce.NewClient(*app_config)

	dsn := fmt.Sprintf(
		"host=%s user=%s password=%s dbname=%s port=%d sslmode=%s",
		app_config.Database.Host,
		app_config.Database.User,
		app_config.Database.Password,
		app_config.Database.DB,
		app_config.Database.Port,
		app_config.Database.SslMode)
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		NamingStrategy: schema.NamingStrategy{
			NoLowerCase: true,
			TablePrefix: "aaa",
		},
	})

	error_handling.Check("Error opening DB connection", err)

	logger.Infoln("Database connected")

	db.AutoMigrate(&local_db_types.ConnectConfig{})
	db.AutoMigrate(&local_db_types.ConnectJob{})

	// fix the schema
	if len(app_config.Sync.Schema) > 0 {
		logger.Infoln("Creating the schema if it doesn't already exist")
		schema_sql := fmt.Sprintf("CREATE SCHEMA IF NOT EXISTS %s", app_config.Sync.Schema)
		db.Exec(schema_sql)
	}

	sobject_schemas := make(map[string]salesforce.SobjectSchemaResult, 0)
	// loop through the objects
	for _, object := range app_config.Sync.Objects {
		object_name := strings.ToLower(object.Name)
		// get the table name
		table_name := fmt.Sprintf("%s.%s",
			app_config.Sync.Schema,
			object_name,
		)

		// make sure the base table exists
		err = db.Table(table_name).AutoMigrate(&SalesforceSobjectBase{})
		error_handling.Check("Error creating account table", err)

		// get the object schema from the org
		// so we can get the correct field type info
		schema_result := sfClient.GetSobjectSchema(object.Name)
		if schema_result == nil {
			logger.Errorln("Issue retrieving schema...skipping object")
			continue
		}
		sobject_schemas[object_name] = *schema_result

		// process the fields
		for _, field := range object.Fields {
			field_name := strings.ToLower(field.Name)
			logger.Debugf("Processing field: %s", field_name)

			// make sure the field exists
			field_found := false
			for _, f := range sobject_schemas[object_name].Fields {
				if strings.EqualFold(f.Name, field.Name) {
					field_type := "text"
					// TODO: determine type
					// create if it doesn't exist
					field_create_sql := fmt.Sprintf(`ALTER TABLE IF EXISTS %s ADD COLUMN IF NOT EXISTS %s %s COLLATE pg_catalog."default";`,
						table_name,
						f.Name,
						field_type,
					)
					logger.Debugln(field_create_sql)
					db.Exec(field_create_sql)
					error_handling.Check(fmt.Sprintf("Error creating field: %s", f.Name), db.Error)
					// move on
					field_found = true
					break
				}
			}

			if !field_found {
				logger.Fatalf("Invalid field in config: %s\n", field.Name)
			}
		}

		// start the job for this object (if allowed)
		if !app_config.Settings.SyncEnabled {
			logger.Infoln("Sync is DISABLED")
			return
		}

		jw := NewJobWrapper(object, 1*time.Minute, logger)
		jw.Exec = func(object_config types.ConfigSyncObject) {
			// check the error count
			if jw.ErrorCount >= 3 {
				logger.Infof("Error count exceeded (%d) for job %s", jw.ErrorCount, jw.JobName)
				jw.Ticker.Stop()
				return
			}

			// start the job object
			connect_job := local_db_types.NewConnectJob(jw.ObjectConfig.Name)

			// get the timestamp for the query
			job_timestamp, err := time.Parse("2006-Jan-02", "1900-Jan-01") // default
			error_handling.Check("Issue parsing date for job timestamp", err)

			var job_rows []local_db_types.ConnectJob
			db.Where("status = 'JobComplete'").Order("started_timestamp desc").First(&job_rows)
			if len(job_rows) > 0 {
				job_timestamp = job_rows[0].ModifiedTimestamp
			}
			logger.Infof("Job timestamp: %s\n", date_helpers.FormatSalesforceTimestamp(job_timestamp))
			connect_job.StartedTimestamp = job_timestamp

			// get the query
			q := sfClient.ConstructBulkJobQuery(
				object_config.Name,
				object_config.FieldNamesAsStringArray(),
				job_timestamp,
			)
			logger.Debugf("Bulk job query: %s", q)
			// set the job config
			bulk_job_config := salesforce.BulkJobConfig{
				Operation: "queryAll",
				Query:     q,
			}

			var job_info salesforce.BulkJobCreateResult
			var job_results salesforce.BulkJobResultsResult

			if !app_config.Sync.Simulated {
				// start a bulk job
				logger.Traceln("Start SalesforceClient.StartBulkJob")
				ji, api_err, err := sfClient.StartBulkJob(bulk_job_config)
				logger.Traceln("End SalesforceClient.StartBulkJob")
				error_handling.Check("Error starting bulk job", err)

				if api_err != nil {
					logger.Errorf("API error: %s\n", api_err)
					jw.ErrorCount += 1
					return
				}

				// store the job info
				job_info = *ji

				// create the job record
				db.Create(connect_job)
				logger.Infof("Job started: %s\n", job_info.Id)

				// wait for it to complete
				for {
					cr := sfClient.GetBulkJobInfo(job_info.Id)
					connect_job.Status = cr.State
					connect_job.ModifiedTimestamp = time.Now()
					db.Save(connect_job)

					if cr.State == "JobComplete" {
						break
					} else if cr.State == "Aborted" {
						break
					} else if cr.State == "Failed" {
						break
					}

					// otherwise it's either InProgress or UploadComplete, so wait to check
					logger.Infof("Not yet complete....waiting 10 seconds")
					time.Sleep(10 * time.Second)
				}

				// pull the results
				logger.Infof("Now it's time to pull the results of the job")
				job_results = *sfClient.GetBulkJobResults(job_info.Id)
			} else {
				// if simulated, pull the data from a file
				f, err := os.ReadFile("sim_data.csv")
				error_handling.Check("Error opening sim data file", err)

				job_results = *sfClient.ExtractFieldsAndRows(string(f))
			}

			if len(job_results.Rows) > 0 {
				// create the conflicts rows
				conflict_statements := make([]string, 0)
				for _, f := range job_results.Fields {
					if strings.ToLower(f) == "id" {
						continue
					}
					conflict_statements = append(conflict_statements, fmt.Sprintf("%s = EXCLUDED.%s", f, f))
				}
				// process rows
				for _, row := range job_results.Rows {
					upsert_sql_template := `
					INSERT INTO %s (%s)
					VALUES (%s)
					ON CONFLICT (id) DO UPDATE SET
						%s;
				`
					col_vals := make([]string, 0)
					row_vals := make([]string, 0)
					for k, v := range row {
						col_vals = append(col_vals, k)
						row_vals = append(row_vals, fmt.Sprintf("'%s'", v))
					}
					upsert_sql := fmt.Sprintf(
						upsert_sql_template,
						"sdo.account",
						strings.Join(col_vals, ","),
						strings.Join(row_vals, ","),
						strings.Join(conflict_statements, ",\n"),
					)
					// fmt.Println(upsert_sql)
					db.Exec(upsert_sql)
					error_handling.Check("Error inserting row", db.Error)
				}
			} else {
				logger.Debugf("No results from the bulk job: %s", job_info.Id)
			}
		}
		jw.Start()
	}

	// NewJobWrapper("Other", 3*time.Second).Start()

	select {} // needed

}

type JobWrapper struct {
	ObjectConfig types.ConfigSyncObject
	JobName      string
	Timeout      time.Duration
	Mutex        sync.Mutex
	Ticker       time.Ticker
	Exec         func(object_config types.ConfigSyncObject)
	ErrorCount   uint

	Logger *log.Logger
}

func NewJobWrapper(object_config types.ConfigSyncObject, timeout time.Duration, logger *log.Logger) *JobWrapper {
	j := &JobWrapper{
		ObjectConfig: object_config,
		JobName:      object_config.Name,
		Timeout:      timeout,
		Ticker:       *time.NewTicker(timeout),
		ErrorCount:   0,
		Logger:       logger,
	}
	return j
}

func (jw *JobWrapper) Start() error {
	go func() {
		// fire immediately
		go func() {
			jw.Mutex.Lock()
			defer jw.Mutex.Unlock()
			fmt.Printf("Run: %s\n", jw.JobName)
			jw.Exec(jw.ObjectConfig)
		}()
		// then start the interval
		for {
			select {
			case <-jw.Ticker.C:
				if jw.Mutex.TryLock() {
					jw.Mutex.Unlock()
					go func() {
						jw.Mutex.Lock()
						defer jw.Mutex.Unlock()
						jw.Logger.Infof("Run: %s\n", jw.JobName)
						jw.Exec(jw.ObjectConfig)
					}()
				} else {
					fmt.Printf("Busy: %s\n", jw.JobName)
				}
			}
		}
	}()
	return nil
}

// INFO RESULT
// {
//     "id": "750Hu00000tQjPpIAK",
//     "operation": "query",
//     "object": "Account",
//     "createdById": "005Hu00000RuBzZIAV",
//     "createdDate": "2025-10-25T15:31:36.000+0000",
//     "systemModstamp": "2025-10-25T15:31:39.000+0000",
//     "state": "JobComplete",
//     "concurrencyMode": "Parallel",
//     "contentType": "CSV",
//     "apiVersion": 65.0,
//     "jobType": "V2Query",
//     "lineEnding": "LF",
//     "columnDelimiter": "COMMA",
//     "numberRecordsProcessed": 94,
//     "retries": 0,
//     "totalProcessingTime": 175,
//     "isPkChunkingSupported": false
// }

// CREATE RESULT
// {
//     "id": "750Hu00000tQgoMIAS",
//     "operation": "query",
//     "object": "Account",
//     "createdById": "005Hu00000RuBzZIAV",
//     "createdDate": "2025-10-25T02:41:29.000+0000",
//     "systemModstamp": "2025-10-25T02:41:29.000+0000",
//     "state": "UploadComplete",
//     "concurrencyMode": "Parallel",
//     "contentType": "CSV",
//     "apiVersion": 65.0,
//     "lineEnding": "LF",
//     "columnDelimiter": "COMMA"
// }

// ERRORS
// [
//   {
//     "errorCode": "API_ERROR",
//     "message": "Unexpected character ('q' (code 113)): expected a valid value (number, String, array, object, 'true', 'false' or 'null') at [line:3, column:19]"
//   }
// ]

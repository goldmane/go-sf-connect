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
	appConfig *types.AppConfig
	sfClient  *salesforce.SalesforceClient
)

func main() {
	log.SetLevel(log.TraceLevel)

	// load the config file
	ac, err := types.NewAppConfig("./config.yml")
	error_handling.Check("Error creating config object", err)
	appConfig = ac

	// set up the SF client
	sfClient = salesforce.NewClient(*appConfig)

	dsn := fmt.Sprintf(
		"host=%s user=%s password=%s dbname=%s port=%d sslmode=%s",
		appConfig.Database.Host,
		appConfig.Database.User,
		appConfig.Database.Password,
		appConfig.Database.DB,
		appConfig.Database.Port,
		appConfig.Database.SslMode)
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		NamingStrategy: schema.NamingStrategy{
			NoLowerCase: true,
			TablePrefix: "aaa",
		},
	})

	if err != nil {
		log.Fatal(err)
	}

	log.Infoln("Database connected")

	db.AutoMigrate(&local_db_types.ConnectConfig{})
	db.AutoMigrate(&local_db_types.ConnectJob{})

	// fix the schema
	if len(appConfig.Sync.Schema) > 0 {
		log.Info("Creating the schema if it doesn't already exist")
		schema_sql := fmt.Sprintf("CREATE SCHEMA IF NOT EXISTS %s", appConfig.Sync.Schema)
		db.Exec(schema_sql)
	}

	sobject_schemas := make(map[string]salesforce.SobjectSchemaResult, 0)
	// loop through the objects
	for _, object := range appConfig.Sync.Objects {
		object_name := strings.ToLower(object.Name)
		// get the table name
		table_name := fmt.Sprintf("%s.%s",
			appConfig.Sync.Schema,
			object_name,
		)

		// make sure the base table exists
		err = db.Table(table_name).AutoMigrate(&SalesforceSobjectBase{})
		error_handling.Check("Error creating account table", err)

		// get the object schema from the org
		// so we can get the correct field type info
		schema_result := sfClient.GetSobjectSchema(object.Name)
		if schema_result == nil {
			log.Println("Issue retrieving schema...skipping object")
			continue
		}
		sobject_schemas[object_name] = *schema_result

		// process the fields
		for _, field := range object.Fields {
			field_name := strings.ToLower(field.Name)
			log.Debugf("Processing field: %s", field_name)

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
					log.Debug(field_create_sql)
					db.Exec(field_create_sql)
					error_handling.Check(fmt.Sprintf("Error creating field: %s", f.Name), db.Error)
					// move on
					field_found = true
					break
				}
			}

			if !field_found {
				log.Fatalf("Invalid field in config: %s\n", field.Name)
			}
		}

		// start the job for this object (if allowed)
		if !appConfig.Settings.SyncEnabled {
			log.Println("Sync is DISABLED")
			return
		}

		jw := NewJobWrapper(object, 1*time.Minute)
		jw.Exec = func(object_config types.ConfigSyncObject) {
			// check the error count
			if jw.ErrorCount >= 3 {
				log.Infof("Error count exceeded (%d) for job %s", jw.ErrorCount, jw.JobName)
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
			fmt.Printf("Job timestamp: %s\n", date_helpers.FormatSalesforceTimestamp(job_timestamp))
			connect_job.StartedTimestamp = job_timestamp

			// get the query
			q := sfClient.ConstructBulkJobQuery(
				object_config.Name,
				object_config.FieldNamesAsStringArray(),
				job_timestamp,
			)
			log.Debugf("Bulk job query: %s", q)
			// set the job config
			bulk_job_config := salesforce.BulkJobConfig{
				Operation: "queryAll",
				Query:     q,
			}

			var job_info salesforce.BulkJobCreateResult
			var job_results salesforce.BulkJobResultsResult

			if !appConfig.Sync.Simulated {
				// start a bulk job
				log.Traceln("Start SalesforceClient.StartBulkJob")
				ji, api_err, err := sfClient.StartBulkJob(bulk_job_config)
				log.Traceln("End SalesforceClient.StartBulkJob")
				error_handling.Check("Error starting bulk job", err)

				if api_err != nil {
					log.Printf("API error: %s\n", api_err)
					jw.ErrorCount += 1
					return
				}

				// store the job info
				job_info = *ji

				// create the job record
				db.Create(connect_job)
				log.Printf("Job started: %s\n", job_info.Id)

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
					fmt.Println("Not yet complete....waiting 10 seconds")
					time.Sleep(10 * time.Second)
				}

				// pull the results
				fmt.Println("Now it's time to pull the results of the job")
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
				log.Debugf("No results from the bulk job: %s", job_info.Id)
			}
		}
		jw.Start()
	}

	// NewJobWrapper("Other", 3*time.Second).Start()

	select {}

}

type JobWrapper struct {
	ObjectConfig types.ConfigSyncObject
	JobName      string
	Timeout      time.Duration
	Mutex        sync.Mutex
	Ticker       time.Ticker
	Exec         func(object_config types.ConfigSyncObject)
	ErrorCount   uint
}

func NewJobWrapper(object_config types.ConfigSyncObject, timeout time.Duration) *JobWrapper {
	j := &JobWrapper{
		ObjectConfig: object_config,
		JobName:      object_config.Name,
		Timeout:      timeout,
		Ticker:       *time.NewTicker(timeout),
		ErrorCount:   0,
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
						fmt.Printf("Run: %s\n", jw.JobName)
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

package salesforce

type SalesforceApiError []struct {
	ErrorCode string `json:"errorCode"`
	Message   string `json:"message"`
}

type BulkJobConfig struct {
	Operation string
	Query     string
}

type BulkJobCreateResult struct {
	Id             string `json:"id"`
	Operation      string `json:"operation"`
	Object         string `json:"object"`
	CreatedById    string `json:"createdById"`
	CreatedDate    string `json:"createdDate"`
	SystemModstamp string `json:"systemModstamp"`
	State          string `json:"state"`
}

type BulkJobInfoResult struct {
	Id                     string  `json:"id"`
	Operation              string  `json:"operation"`
	Object                 string  `json:"object"`
	CreatedById            string  `json:"createdById"`
	CreatedDate            string  `json:"createdDate"`
	SystemModstamp         string  `json:"systemModstamp"`
	State                  string  `json:"state"`
	ConcurrencyMode        string  `json:"concurrencyMode"`
	ContentType            string  `json:"contentType"`
	ApiVersion             float32 `json:"apiVersion"`
	JobType                string  `json:"jobType"`
	LineEnding             string  `json:"lineEnding"`
	ColumnDelimiter        string  `json:"columnDelimiter"`
	NumberRecordsProcessed uint    `json:"numberRecordsProcessed"`
	Retries                uint    `json:"retries"`
	TotalProcessingTime    uint    `json:"totalProcessingTime"`
	IsPkChunkingSupported  bool    `json:"isPkChunkingSupported"`
}

type BulkJobResultRow struct {
}
type BulkJobResultsResult struct {
	Fields []string
	Rows   map[string]map[string]string
}

type SobjectSchemaResult struct {
	Custom bool `json:"custom"`
	Fields []struct {
		Custom bool   `json:"custom"`
		Label  string `json:"label"`
		Length uint   `json:"length"`
		Name   string `json:"name"`
		Type   string `json:"type"`
	} `json:"fields"`
}

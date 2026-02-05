package salesforce

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/goldmane/go-sf-connect/pkg/types"
	date_helpers "github.com/goldmane/go-sf-connect/pkg/util/dates"
	error_handling "github.com/goldmane/go-sf-connect/pkg/util/errors"
	"github.com/huandu/go-sqlbuilder"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"

	log "github.com/sirupsen/logrus"
)

var (
	oauth_config *clientcredentials.Config
	oauth_token  *oauth2.Token
)

type SalesforceClient struct {
}

func NewClient(config types.AppConfig) *SalesforceClient {
	ret := &SalesforceClient{}

	// validate the required params from
	if len(config.Salesforce.ClientId) == 0 {
		log.Fatalln("Missing ClientId in config")
	}

	if len(config.Salesforce.ClientSecret) == 0 {
		log.Fatalln("Missing ClientSecret in config")
	}

	if len(config.Salesforce.Domain) == 0 {
		log.Fatalln("Missing Domain in config")
	}

	// set up the config object
	oauth_config = &clientcredentials.Config{
		ClientID:     config.Salesforce.ClientId,
		ClientSecret: config.Salesforce.ClientSecret,
		TokenURL:     config.Salesforce.Domain + "/services/oauth2/token",
	}

	return ret
}

func (c SalesforceClient) GetAccessToken() string {
	if oauth_token == nil {
		log.Trace("Init oauth token")
		t, err := oauth_config.Token(context.Background())
		error_handling.Check("Issue getting oauth token", err)

		oauth_token = t
	}

	return oauth_token.AccessToken
}

func (c SalesforceClient) StartBulkJob(config BulkJobConfig) (*BulkJobCreateResult, *SalesforceApiError, error) {
	url := "https://egoldman-241021-976-demo.my.salesforce.com/services/data/v65.0/jobs/query"
	method := "POST"

	payload := strings.NewReader(fmt.Sprintf(`
		{
			"operation" : "%s",
			"query" : "%s"
		} 
	`, config.Operation, config.Query))

	client := &http.Client{}
	req, err := http.NewRequest(method, url, payload)

	if err != nil {
		fmt.Println(err)
		return nil, nil, err
	}
	req.Header.Add("Content-Type", "application/json")
	req.Header.Add("Authorization", fmt.Sprintf("Bearer %s", c.GetAccessToken()))

	res, err := client.Do(req)
	error_handling.Check("Error executing create job request", err)

	defer res.Body.Close()

	body, err := io.ReadAll(res.Body)
	error_handling.Check("Error reading body", err)

	if res.StatusCode != 200 {
		log.Errorf("Non-success status code starting job: %d\n", res.StatusCode)
		var api_error SalesforceApiError
		err = json.Unmarshal(body, &api_error)
		return nil, &api_error, err
	}

	// fmt.Println(string(body))

	var cr BulkJobCreateResult
	err = json.Unmarshal(body, &cr)
	error_handling.Check("Error unmarshaling the result", err)

	return &cr, nil, nil
}

func (c SalesforceClient) GetBulkJobInfo(jobId string) *BulkJobInfoResult {
	url := fmt.Sprintf("https://egoldman-241021-976-demo.my.salesforce.com/services/data/v65.0/jobs/query/%s", jobId)
	method := "GET"

	client := &http.Client{}
	req, err := http.NewRequest(method, url, nil)

	if err != nil {
		fmt.Println(err)
		return nil
	}
	req.Header.Add("Authorization", fmt.Sprintf("Bearer %s", c.GetAccessToken()))
	// req.Header.Add("Cookie", "BrowserId=dVj1ltOFEe-IxS8D34gr6Q; CookieConsentPolicy=0:1; LSKey-c$CookieConsentPolicy=0:1")

	res, err := client.Do(req)
	if err != nil {
		fmt.Println(err)
		return nil
	}
	defer res.Body.Close()

	body, err := io.ReadAll(res.Body)
	if err != nil {
		fmt.Println(err)
		return nil
	}
	fmt.Println(string(body))

	var cr BulkJobInfoResult
	err = json.Unmarshal(body, &cr)
	error_handling.Check("Error unmarshaling the result", err)

	return &cr
}

func (c SalesforceClient) GetBulkJobResults(jobId string) *BulkJobResultsResult {
	url := fmt.Sprintf("https://egoldman-241021-976-demo.my.salesforce.com/services/data/v65.0/jobs/query/%s/results", jobId)
	method := "GET"

	client := &http.Client{}
	req, err := http.NewRequest(method, url, nil)

	if err != nil {
		fmt.Println(err)
		return nil
	}
	req.Header.Add("Content-Type", "application/json")
	req.Header.Add("Accept", "text/csv")
	req.Header.Add("Authorization", fmt.Sprintf("Bearer %s", c.GetAccessToken()))

	res, err := client.Do(req)
	if err != nil {
		fmt.Println(err)
		return nil
	}
	defer res.Body.Close()

	body, err := io.ReadAll(res.Body)
	if err != nil {
		fmt.Println(err)
		return nil
	}
	fmt.Println(string(body))

	return c.ExtractFieldsAndRows(string(body))
}

func (c SalesforceClient) ExtractFieldsAndRows(body string) *BulkJobResultsResult {
	results := &BulkJobResultsResult{
		Rows: make(map[string]map[string]string),
	}
	// parse the CSV
	reader := csv.NewReader(strings.NewReader(string(body)))
	rows, err := reader.ReadAll()
	error_handling.Check("Error reading csv data", err)

	for i, r := range rows {
		// store the fields
		if i == 0 {
			results.Fields = append(results.Fields, r...)
			continue
		}

		// store the rows
		m := make(map[string]string)
		for j, v := range r {
			m[results.Fields[j]] = v
		}
		results.Rows[m["Id"]] = m
	}

	return results
}

func (c SalesforceClient) GetSobjectSchema(object_name string) *SobjectSchemaResult {
	url := fmt.Sprintf(
		"https://egoldman-241021-976-demo.my.salesforce.com/services/data/v65.0/sobjects/%s/describe",
		object_name,
	)
	method := "GET"

	client := &http.Client{}
	req, err := http.NewRequest(method, url, nil)

	if err != nil {
		fmt.Println(err)
		return nil
	}
	req.Header.Add("Content-Type", "application/json")
	req.Header.Add("Authorization", fmt.Sprintf("Bearer %s", c.GetAccessToken()))

	res, err := client.Do(req)
	if err != nil {
		fmt.Println(err)
		return nil
	}
	defer res.Body.Close()

	body, err := io.ReadAll(res.Body)
	if err != nil {
		fmt.Println(err)
		return nil
	}
	// fmt.Println(string(body))

	var cr SobjectSchemaResult
	err = json.Unmarshal(body, &cr)
	error_handling.Check("Error unmarshaling the result", err)

	return &cr
}

func (c SalesforceClient) ConstructBulkJobQuery(
	object_name string,
	fields []string,
	since_timestamp time.Time,
) string {
	default_fields := []string{
		"Id",
		"Name",
		"LastModifiedById",
		"LastModifiedDate",
		"CreatedById",
		"CreatedDate",
		"SystemModstamp",
		"RecordTypeId",
	}
	fields_map := make(map[string]bool)
	for _, v := range default_fields {
		fields_map[v] = true
	}
	for _, v := range fields {
		fields_map[v] = true
	}

	return sqlbuilder.
		Select(strings.Join(slices.Collect(maps.Keys(fields_map)), ",")).
		From(object_name).
		Where(fmt.Sprintf("SystemModstamp > %s", date_helpers.FormatSalesforceTimestamp(since_timestamp))).
		String()
}

// job_timestamp.Format("2006-01-02T15:00:00Z")

package date_helpers

import "time"

const (
	SF_DATE_FORMAT_STRING = "2006-01-02T15:00:00Z"
)

func FormatSalesforceTimestamp(t time.Time) string {
	return t.Format(SF_DATE_FORMAT_STRING)
}

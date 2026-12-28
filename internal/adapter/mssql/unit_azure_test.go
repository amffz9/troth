package mssql

import (
	"errors"
	"strings"
	"testing"

	"troth/internal/model"
)

// Azure SQL Database lacks the view a database's GUID is read from. The
// server only says "Invalid object name"; Troth says what that means. Other
// errors are left as they are.
func TestExplainAzure(t *testing.T) {
	missing := &model.Error{Kind: model.ErrOther, Code: 208, Message: "Invalid object name 'sys.database_recovery_status'."}
	var explained *model.Error
	if !errors.As(explainAzure(missing), &explained) || explained.Code != 208 ||
		!strings.Contains(explained.Message, "Azure SQL Database") || !strings.Contains(explained.Message, missing.Message) {
		t.Errorf("not explained: %v", explainAzure(missing))
	}
	for _, other := range []error{
		&model.Error{Kind: model.ErrOther, Code: 208, Message: "Invalid object name 'sys.tables'."},
		&model.Error{Kind: model.ErrLoginRefused, Message: "Login failed."},
		errors.New("plain"),
	} {
		if got := explainAzure(other); got != other {
			t.Errorf("changed %v into %v", other, got)
		}
	}
}

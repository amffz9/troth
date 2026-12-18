package mssql

import (
	"database/sql"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"

	mssqldrv "github.com/microsoft/go-mssqldb"

	"troth/internal/model"
)

// Values are shown as text that loses nothing: every digit of a number, every
// fraction of a second, and bytes as 0x....

// valueText turns a value of one column into text. The value is not NULL.
type valueText func(value any) string

// describeColumn names a column's type as SQL writes it and chooses how its
// values are shown.
func describeColumn(column *sql.ColumnType) (model.QueryColumn, valueText) {
	name := strings.ToLower(column.DatabaseTypeName())
	described := model.QueryColumn{Name: column.Name(), Type: name}
	switch name {
	case "char", "varchar", "nchar", "nvarchar", "binary", "varbinary":
		if length, ok := column.Length(); ok {
			described.Type = name + lengthText(name, length)
		}
	case "decimal":
		if precision, scale, ok := column.DecimalSize(); ok {
			described.Type = fmt.Sprintf("decimal(%d,%d)", precision, scale)
		}
		described.Numeric = true
	case "tinyint", "smallint", "int", "bigint", "money", "smallmoney", "float", "real":
		described.Numeric = true
	}
	switch name {
	case "date":
		return described, timeAs("2006-01-02")
	case "datetime":
		return described, timeAs("2006-01-02 15:04:05.000")
	case "smalldatetime":
		return described, timeAs("2006-01-02 15:04:05")
	case "datetime2":
		return described, timeAs("2006-01-02 15:04:05.9999999")
	case "datetimeoffset":
		return described, timeAs("2006-01-02 15:04:05.9999999 -07:00")
	case "time":
		return described, timeAs("15:04:05.9999999")
	case "uniqueidentifier":
		return described, guidText
	case "decimal", "money", "smallmoney":
		return described, func(value any) string {
			if digits, ok := value.([]byte); ok {
				return string(digits)
			}
			return anyText(value)
		}
	case "real":
		return described, func(value any) string {
			if number, ok := value.(float64); ok {
				return strconv.FormatFloat(number, 'g', -1, 32)
			}
			return anyText(value)
		}
	}
	return described, anyText
}

// longestInline is the longest n in varchar(n) and varbinary(n); a longer
// column was declared with max.
const longestInline = 8000

func lengthText(name string, length int64) string {
	if length > longestInline {
		return "(max)"
	}
	return fmt.Sprintf("(%d)", length)
}

func timeAs(layout string) valueText {
	return func(value any) string {
		if moment, ok := value.(time.Time); ok {
			return moment.Format(layout)
		}
		return anyText(value)
	}
}

// guidText writes a GUID as SQL Server does: its first three parts are stored
// with the last byte first.
func guidText(value any) string {
	raw, ok := value.([]byte)
	if !ok || len(raw) != 16 {
		return anyText(value)
	}
	return fmt.Sprintf("%02X%02X%02X%02X-%02X%02X-%02X%02X-%X-%X",
		raw[3], raw[2], raw[1], raw[0], raw[5], raw[4], raw[7], raw[6], raw[8:10], raw[10:])
}

// anyText is for values whose Go type says enough.
func anyText(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case []byte:
		return "0x" + strings.ToUpper(hex.EncodeToString(v))
	case int64:
		return strconv.FormatInt(v, 10)
	case float64:
		return strconv.FormatFloat(v, 'g', -1, 64)
	case bool:
		if v {
			return "1"
		}
		return "0"
	case time.Time:
		return v.Format("2006-01-02 15:04:05.9999999")
	}
	return fmt.Sprint(value)
}

// driverArguments turns a batch's parameters into the driver's own, which it
// sends through sp_executesql. Each kind has the type that its value needs:
// ASCII text goes as varchar, so that it meets a varchar column without a
// conversion; any other text as nvarchar. The driver writes a varchar as the
// string's bytes, so only ASCII is sure to arrive as it was.
func driverArguments(parameters []model.QueryParameter) ([]any, error) {
	args := make([]any, 0, len(parameters))
	for _, parameter := range parameters {
		value, err := driverValue(parameter)
		if err != nil {
			return nil, &model.Error{Kind: model.ErrOther, Message: fmt.Sprintf("the value of @%s cannot be sent: %v", parameter.Name, err)}
		}
		args = append(args, sql.Named(parameter.Name, value))
	}
	return args, nil
}

func driverValue(parameter model.QueryParameter) (any, error) {
	switch parameter.Kind {
	case model.ParamNull:
		return nil, nil
	case model.ParamInteger:
		return strconv.ParseInt(parameter.Text, 10, 64)
	case model.ParamFloat:
		return strconv.ParseFloat(parameter.Text, 64)
	case model.ParamText:
		if len(parameter.Text) > longestInline {
			return mssqldrv.VarCharMax(parameter.Text), nil
		}
		return mssqldrv.VarChar(parameter.Text), nil
	case model.ParamBytes:
		return hex.DecodeString(parameter.Text)
	case model.ParamDecimal, model.ParamNText:
		// The driver has no exact decimal, so a number with a fraction goes as
		// its text, which the server converts where it meets a column.
		return parameter.Text, nil
	}
	return nil, fmt.Errorf("unknown kind %d", parameter.Kind)
}

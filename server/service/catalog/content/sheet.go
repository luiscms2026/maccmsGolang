package content

import (
	"bytes"
	"encoding/csv"
	"errors"
	"github.com/xuri/excelize/v2"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

var ErrSheet = errors.New("invalid content table")

const MaxSheetBytes = 20 << 20

type SheetRow struct {
	ID     int32
	Name   string
	TypeID int32
	Fields map[string]string `gorm:"-"`
}

func (row SheetRow) Cells(fields []string) []string {
	cells := []string{strconv.Itoa(int(row.ID)), row.Name, strconv.Itoa(int(row.TypeID))}
	for _, field := range fields {
		cells = append(cells, row.Fields[field])
	}
	return cells
}
func EncodeSheet(resource, format string, rows []SheetRow) ([]byte, error) {
	header := []string{resource + "_id", resource + "_name", "type_id"}
	fields := sheetFields(resource)
	if len(fields) == 0 {
		return nil, ErrSheet
	}
	for _, field := range fields {
		header = append(header, sheetColumn(resource, field))
	}
	if format == "csv" {
		var output bytes.Buffer
		output.WriteString("\ufeff")
		writer := csv.NewWriter(&output)
		if err := writer.Write(header); err != nil {
			return nil, err
		}
		for _, row := range rows {
			cells := row.Cells(fields)
			for index, value := range cells {
				trimmed := strings.TrimSpace(value)
				if trimmed != "" && strings.ContainsAny(trimmed[:1], "=+-@") || strings.HasPrefix(value, "\t") || strings.HasPrefix(value, "\r") {
					cells[index] = "'" + value
				}
			}
			if err := writer.Write(cells); err != nil {
				return nil, err
			}
		}
		writer.Flush()
		return output.Bytes(), writer.Error()
	}
	if format != "xlsx" {
		return nil, ErrSheet
	}
	book := excelize.NewFile()
	defer book.Close()
	sheet := book.GetSheetName(0)
	for index := 0; index <= len(rows); index++ {
		cells := header
		if index > 0 {
			cells = rows[index-1].Cells(fields)
		}
		for column, value := range cells {
			address, err := excelize.CoordinatesToCellName(column+1, index+1)
			if err != nil {
				return nil, err
			}
			if utf8.RuneCountInString(value) > 32767 {
				return nil, ErrSheet
			}
			if err = book.SetCellStr(sheet, address, value); err != nil {
				return nil, err
			}
		}
	}
	output, err := book.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}

type ImportResult struct {
	Created        int      `json:"created"`
	Updated        int      `json:"updated"`
	Imported       int      `json:"imported"`
	Failed         int      `json:"failed"`
	Ignored        int      `json:"ignored_rows"`
	IgnoredColumns []string `json:"ignored_columns"`
	Errors         []int    `json:"errors"`
}

func ImportSheet(resource, format string, data []byte, save func(SheetRow) error) (ImportResult, error) {
	result := ImportResult{IgnoredColumns: []string{}, Errors: []int{}}
	if len(data) == 0 || len(data) > MaxSheetBytes {
		return result, ErrSheet
	}
	var read func() ([]string, error)
	switch format {
	case "csv", "txt":
		if bytes.HasPrefix(data, []byte("PK\x03\x04")) || bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
			return result, ErrSheet
		}
		reader := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, []byte("\ufeff"))))
		read = reader.Read
	case "xlsx":
		book, err := excelize.OpenReader(bytes.NewReader(data), excelize.Options{UnzipSizeLimit: 64 << 20, UnzipXMLSizeLimit: 8 << 20})
		if err != nil {
			return result, ErrSheet
		}
		defer book.Close()
		rows, err := book.Rows(book.GetSheetName(0))
		if err != nil {
			return result, ErrSheet
		}
		defer rows.Close()
		read = func() ([]string, error) {
			if !rows.Next() {
				if err := rows.Error(); err != nil {
					return nil, err
				}
				return nil, io.EOF
			}
			return rows.Columns()
		}
	default:
		return result, ErrSheet
	}
	header, err := read()
	if err != nil || len(header) > 256 {
		return result, ErrSheet
	}
	columns := map[string]int{}
	known := map[string]string{resource + "_name": "name", resource + "_id": "id", "type_id": "type_id"}
	for _, field := range sheetFields(resource) {
		known[sheetColumn(resource, field)] = field
	}
	for index, key := range header {
		key = strings.TrimSpace(key)
		if _, supported := known[key]; supported {
			if _, exists := columns[key]; exists {
				return result, ErrSheet
			}
			columns[key] = index
		} else {
			result.IgnoredColumns = append(result.IgnoredColumns, key)
		}
	}
	for _, key := range []string{resource + "_name", "type_id"} {
		if _, ok := columns[key]; !ok {
			return result, ErrSheet
		}
	}
	var inputs []SheetRow
	for {
		cells, err := read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return result, ErrSheet
		}
		if len(inputs) >= 2000 {
			result.Ignored++
			continue
		}
		get := func(key string) string {
			index, ok := columns[key]
			if !ok || index >= len(cells) {
				return ""
			}
			return strings.TrimSpace(cells[index])
		}
		name := get(resource + "_name")
		category, categoryErr := strconv.ParseUint(get("type_id"), 10, 16)
		idText := get(resource + "_id")
		if idText == "" {
			idText = "0"
		}
		id, idErr := strconv.ParseUint(idText, 10, 31)
		if categoryErr != nil || idErr != nil || category == 0 || utf8.RuneCountInString(name) > 255 {
			name = ""
		}
		fields := map[string]string{}
		for key := range columns {
			field := known[key]
			if field != "id" && field != "name" && field != "type_id" {
				fields[field] = get(key)
			}
		}
		inputs = append(inputs, SheetRow{ID: int32(id), Name: name, TypeID: int32(category), Fields: fields})
	}
	if len(inputs) == 0 {
		return result, ErrSheet
	}
	for index, row := range inputs {
		if row.Name == "" || save(row) != nil {
			result.Failed++
			if len(result.Errors) < 15 {
				result.Errors = append(result.Errors, index+2)
			}
			continue
		}
		result.Imported++
		if row.ID > 0 {
			result.Updated++
		} else {
			result.Created++
		}
	}
	return result, nil
}

package content

import (
	"strings"
	"testing"
)

func TestContentSheets(test *testing.T) {
	for _, format := range []string{"csv", "xlsx"} {
		data, err := EncodeSheet("art", format, []SheetRow{{ID: 7, Name: "合成", TypeID: 2, Fields: map[string]string{"source_name": "合成来源", "level": "4"}}, {ID: 8, Name: "=1+2", TypeID: 3}})
		if err != nil {
			test.Fatal(err)
		}
		var rows []SheetRow
		result, err := ImportSheet("art", format, data, func(row SheetRow) error { rows = append(rows, row); return nil })
		if len(rows) != 2 || rows[0].Fields["source_name"] != "合成来源" || *rows[0].Small("level") != 4 {
			test.Fatalf("%s lost extended fields", format)
		}
		if err != nil || result.Updated != 2 || len(rows) != 2 || rows[0].Name != "合成" || format == "csv" && strings.HasPrefix(rows[1].Name, "=") {
			test.Fatalf("%s: %+v %v", format, result, err)
		}
	}
	if _, err := ImportSheet("vod", "csv", []byte("vod_name,type_id\nvalid,2\nbroken"), func(row SheetRow) error { test.Fatal("parsed a partial file"); return nil }); err == nil {
		test.Fatal("invalid CSV accepted")
	}
}

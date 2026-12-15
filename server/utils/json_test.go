package utils

import (
	"testing"
)

func TestGetJSONKeys(t *testing.T) {
	var jsonStr = `
	{
		"Name": "test",
		"TableName": "test",
		"TemplateID": "test",
		"TemplateInfo": "test",
		"Limit": 0
}`
	keys, err := GetJSONKeys(jsonStr)
	if err != nil {
		t.Errorf("GetJSONKeys() error = %v", err)
		return
	}
	if len(keys) != 5 {
		t.Errorf("GetJSONKeys() len = %d, want 5", len(keys))
		return
	}
	want := []string{"Name", "TableName", "TemplateID", "TemplateInfo", "Limit"}
	for i, key := range want {
		if keys[i] != key {
			t.Errorf("GetJSONKeys() keys[%d] = %q, want %q", i, keys[i], key)
		}
	}
}

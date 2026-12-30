package content

import (
	"encoding/json"
	"strconv"
)

type BatchResult struct {
	Matched    int     `json:"matched"`
	Updated    int     `json:"updated"`
	Skipped    int     `json:"skipped"`
	SkippedIDs []int32 `json:"skipped_ids"`
}

func BatchUint(raw any, max uint32) (uint32, bool) {
	number, ok := raw.(json.Number)
	if !ok {
		return 0, false
	}
	value, err := strconv.ParseUint(number.String(), 10, 32)
	return uint32(value), err == nil && value <= uint64(max)
}

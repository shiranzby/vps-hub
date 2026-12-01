package main

import (
	"encoding/json"
	"testing"
)

func TestSpeedTotalsUsesActualUploadBytes(t *testing.T) {
	var rows []speedRec
	err := json.Unmarshal([]byte(`[
		{"cn_bytes":100,"hk_bytes":200,"cn_up_bytes":30,"up_code":200,"up_bytes":40},
		{"up_code":200,"up_bytes":0},
		{"up_code":200},
		{"up_code":413,"up_bytes":50}
	]`), &rows)
	if err != nil {
		t.Fatal(err)
	}
	down, up, total := speedTotals(rows)
	if down != 300 || up != 120+upBytesPerRun || total != down+up {
		t.Fatalf("actual, failed and legacy upload totals mixed: %d %d %d", down, up, total)
	}
}

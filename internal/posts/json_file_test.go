package posts

import (
	"errors"
	"strings"
	"testing"
)

func TestJSONValidation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, input, code, kind string
		depth, count            int
	}{
		{"tokens", "\uFEFF \r\n" + `{"__proto__":9007199254740993,"number":-0e+12,"nested":[false,["\"\uD83D\uDE00"]],"a/b~":null}`, "", "object", 3, 4},
		{"false", " false ", "", "boolean", 0, -1},
		{"null", "null", "", "null", 0, -1},
		{"empty object", "{}", "", "object", 1, 0},
		{"empty array", "[]", "", "array", 1, 0},
		{"large exponent", "-0.10E+999999", "", "number", 0, -1},
		{"separate scopes", `[{"x":1},{"\u0078":2}]`, "", "array", 2, 2},
		{"limit", strings.Repeat("[", 256) + "0" + strings.Repeat("]", 256), "", "array", 256, 1},
		{"huge scalar", "\"" + strings.Repeat("雪", 100_000) + "\"", "", "string", 0, -1},
		{"empty", " \t\n", "json_value", "", 0, 0},
		{"double BOM", "\uFEFF\uFEFFnull", "json_value", "", 0, 0},
		{"trailing", "false null", "json_trailing_data", "", 0, 0},
		{"comment", "/* x */ false", "json_value", "", 0, 0},
		{"trailing array comma", "[false,]", "json_value", "", 0, 0},
		{"trailing object comma", `{"x":0,}`, "json_member", "", 0, 0},
		{"infinite", "-Infinity", "json_number", "", 0, 0},
		{"nan", "NaN", "json_value", "", 0, 0},
		{"empty exponent", "1e-", "json_number", "", 0, 0},
		{"leading zero", "01", "json_number", "", 0, 0},
		{"bad escape", `"\q"`, "json_escape", "", 0, 0},
		{"bad hex", `"\u000X"`, "json_escape", "", 0, 0},
		{"high surrogate", `"\uD800"`, "json_surrogate", "", 0, 0},
		{"low surrogate", `"\uDC00"`, "json_surrogate", "", 0, 0},
		{"raw control", "\"\t\"", "json_string", "", 0, 0},
		{"nul", "\"\x00\"", "nul_byte", "", 0, 0},
		{"encoding", "\"\xff\"", "invalid_utf8", "", 0, 0},
		{"duplicate", `{"secretKey":1,"secre\u0074Key":2}`, "json_duplicate_key", "", 0, 0},
		{"duplicate astral", `{"🎉":1,"\ud83c\udf89":2}`, "json_duplicate_key", "", 0, 0},
		{"too deep", strings.Repeat("[", 257) + "0" + strings.Repeat("]", 257), "json_depth", "", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			facts, err := ValidateJSON(t.Context(), strings.NewReader(tc.input))
			if tc.code != "" {
				var rejection *FileRejection
				if !errors.As(err, &rejection) || rejection.Finding.Code != tc.code {
					t.Fatalf("want %s, got %v", tc.code, err)
				}
				got := rejection.Finding
				if got.Offset == nil || *got.Offset < 0 || *got.Offset > int64(len(tc.input)) || got.Line < 1 || got.Column < 1 ||
					strings.Contains(err.Error(), "secretKey") || tc.name == "duplicate" && got.Pointer != nil {
					t.Fatalf("unsafe or missing position: %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			idx := facts.JSON
			desc := FileDescriptor{Format: FormatJSON, JSON: idx, SizeBytes: int64(len(tc.input)), Lines: facts.sourceLines, Checkpoints: facts.Checkpoints}
			if !desc.validJSONIndex() || !desc.validCheckpoints() || idx.Root.Type != tc.kind || idx.Depth != tc.depth {
				t.Fatalf("index mismatch: %+v", idx)
			}
			stats := facts.Stats
			if stats.JSONRoot != tc.kind || stats.JSONDepth == nil || *stats.JSONDepth != tc.depth ||
				tc.count < 0 && stats.JSONCount != nil || tc.count >= 0 && (stats.JSONCount == nil || *stats.JSONCount != tc.count) {
				t.Fatalf("stats mismatch: %+v", stats)
			}
			if strings.HasPrefix(tc.input, "\uFEFF") && (len(facts.Warnings) != 1 || facts.Warnings[0].Code != "json_bom") {
				t.Fatalf("BOM warning missing: %+v", facts.Warnings)
			}
		})
	}
}

func TestJSONDiagnosticArrayPointer(t *testing.T) {
	t.Parallel()
	_, err := ValidateJSON(t.Context(), strings.NewReader("[\r\n [0, false, ?]]"))
	var bad *FileRejection
	if !errors.As(err, &bad) {
		t.Fatalf("want rejection, got %v", err)
	}
	f := bad.Finding
	if f.Line != 2 || f.Column != 13 || f.Offset == nil || *f.Offset != 15 || f.Pointer == nil || *f.Pointer != "/0/2" {
		t.Fatalf("unexpected diagnostic: %+v", f)
	}
}

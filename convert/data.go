package convert

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"

	"github.com/pelletier/go-toml/v2"
	"go.yaml.in/yaml/v3"
)

// Data converts structured data between JSON, YAML and TOML, and CSV to
// JSON, in pure Go with no external tools.
type Data struct{}

var (
	dataFormats = newSet("json", "yaml", "toml")
	dataIn      = union(dataFormats, newSet("csv"))
)

func (Data) Name() string { return "data" }

func (Data) Supports(in, out string) bool {
	if in == "csv" && out == "toml" {
		return false // a CSV becomes a list, and TOML needs a table at the top
	}
	return dataIn[in] && dataFormats[out] && in != out
}

func (Data) Formats() ([]string, []string) { return dataIn.sorted(), dataFormats.sorted() }

func (Data) Convert(ctx context.Context, in, out string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	raw, err := os.ReadFile(in)
	if err != nil {
		return err
	}
	v, err := decodeData(Ext(in), raw)
	if err != nil {
		return fmt.Errorf("reading %s: %w", in, err)
	}
	encoded, err := encodeData(Ext(out), v)
	if err != nil {
		return fmt.Errorf("writing %s: %w", out, err)
	}
	return os.WriteFile(out, encoded, 0o644)
}

func decodeData(format string, raw []byte) (any, error) {
	var v any
	var err error
	switch format {
	case "json":
		err = json.Unmarshal(raw, &v)
	case "yaml":
		err = yaml.Unmarshal(raw, &v)
	case "toml":
		var m map[string]any
		err = toml.Unmarshal(raw, &m)
		v = m
	case "csv":
		v, err = decodeCSV(raw)
	default:
		err = fmt.Errorf("unknown data format %q", format)
	}
	return v, err
}

func encodeData(format string, v any) ([]byte, error) {
	switch format {
	case "json":
		b, err := json.MarshalIndent(v, "", "  ")
		return append(b, '\n'), err
	case "yaml":
		var buf bytes.Buffer
		enc := yaml.NewEncoder(&buf)
		enc.SetIndent(2)
		if err := enc.Encode(v); err != nil {
			return nil, err
		}
		return buf.Bytes(), enc.Close()
	case "toml":
		if _, ok := v.(map[string]any); !ok {
			return nil, fmt.Errorf("TOML needs a table (key/value object) at the top level, got %T", v)
		}
		return toml.Marshal(v)
	}
	return nil, fmt.Errorf("unknown data format %q", format)
}

// decodeCSV reads a CSV with a header row into a list of objects keyed by
// the header names.
func decodeCSV(raw []byte) (any, error) {
	r := csv.NewReader(bytes.NewReader(raw))
	r.FieldsPerRecord = -1
	rows, err := r.ReadAll()
	if err != nil {
		return nil, err
	}
	records := []map[string]any{}
	if len(rows) == 0 {
		return records, nil
	}
	header := rows[0]
	for _, row := range rows[1:] {
		rec := make(map[string]any, len(header))
		for i, name := range header {
			if i < len(row) {
				rec[name] = row[i]
			} else {
				rec[name] = ""
			}
		}
		records = append(records, rec)
	}
	return records, nil
}

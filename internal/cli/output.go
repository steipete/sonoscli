package cli

import (
	"encoding/json"
	"errors"
	"io"
	"maps"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

const (
	formatPlain = "plain"
	formatJSON  = "json"
	formatTSV   = "tsv"
)

func normalizeFormat(format string) (string, error) {
	switch format {
	case formatPlain, formatJSON, formatTSV:
		return format, nil
	default:
		return "", errors.New("invalid --format (expected plain|json|tsv): " + format)
	}
}

func isJSON(flags *rootFlags) bool { return flags.Format == formatJSON }
func isTSV(flags *rootFlags) bool  { return flags.Format == formatTSV }

var tsvCell = strings.NewReplacer("\t", " ", "\r", " ", "\n", " ")

func writeTSVRow(w io.Writer, cells ...string) error {
	var row strings.Builder
	for i, cell := range cells {
		if i != 0 {
			row.WriteByte('\t')
		}
		row.WriteString(tsvCell.Replace(cell))
	}
	row.WriteByte('\n')
	_, err := io.WriteString(w, row.String())
	return err
}

func writeTable(cmd *cobra.Command, flags *rootFlags, header []string, rows [][]string) error {
	out := cmd.OutOrStdout()
	if isTSV(flags) {
		for _, row := range rows {
			if err := writeTSVRow(out, row...); err != nil {
				return err
			}
		}
		return nil
	}

	w := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	if len(header) > 0 {
		if _, err := io.WriteString(w, strings.Join(header, "\t")+"\n"); err != nil {
			return err
		}
	}
	for _, row := range rows {
		if _, err := io.WriteString(w, strings.Join(row, "\t")+"\n"); err != nil {
			return err
		}
	}
	return w.Flush()
}

func writeJSON(cmd *cobra.Command, v any) error {
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func writeJSONLine(cmd *cobra.Command, v any) error {
	enc := json.NewEncoder(cmd.OutOrStdout())
	return enc.Encode(v)
}

func writeOK(cmd *cobra.Command, flags *rootFlags, action string, extra map[string]any) error {
	if !isJSON(flags) {
		return nil
	}
	out := map[string]any{
		"ok":     true,
		"action": action,
	}
	maps.Copy(out, extra)
	return writeJSON(cmd, out)
}

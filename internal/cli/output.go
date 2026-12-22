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

func (a *app) isJSON() bool { return a.flags.Format == formatJSON }
func (a *app) isTSV() bool  { return a.flags.Format == formatTSV }

func tsvCell(s string) string {
	return strings.NewReplacer("\t", " ", "\r", " ", "\n", " ").Replace(s)
}

func writeTSVRow(w io.Writer, cells ...string) error {
	var row strings.Builder
	for i, cell := range cells {
		if i != 0 {
			row.WriteByte('\t')
		}
		row.WriteString(tsvCell(cell))
	}
	row.WriteByte('\n')
	_, err := io.WriteString(w, row.String())
	return err
}

func (a *app) writeTable(cmd *cobra.Command, header []string, rows [][]string) error {
	out := cmd.OutOrStdout()
	if a.isTSV() {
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

func (a *app) writeOK(cmd *cobra.Command, action string, extra map[string]any) error {
	if !a.isJSON() {
		return nil
	}
	out := map[string]any{
		"ok":     true,
		"action": action,
	}
	maps.Copy(out, extra)
	return writeJSON(cmd, out)
}

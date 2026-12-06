package api

import (
	"encoding/csv"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Logs and records as CSV files: GET /api/v1/sessions, /commands, /file-transfers, /audit and /sign-ins
// answer with ?format=csv (or Accept: text/csv) the rows their filters select, newest first, as one CSV
// file of at most exportCap rows, for the console's Export CSV and for scripts alike. The columns are the
// JSON answer's fields. A cell that a spreadsheet would take for a formula (it starts with =, +, -, @, a
// tab or a carriage return) starts with a single quote instead. The headers say how many rows the file
// holds (X-Export-Rows), how many match where that is known (X-Total-Count), and whether the cap or
// limit cut the export (X-Export-Truncated).

// exportCap is the most rows one export holds.
const exportCap = 10000

// exportPage is how many rows an export reads at a time: the most the logs give in one query.
const exportPage = 1000

// wantsCSV reports whether r asks for CSV: ?format=csv, or an Accept header that prefers text/csv. It
// answers bad_input for a format it does not know, and ok false then.
func wantsCSV(w http.ResponseWriter, r *http.Request) (csv, ok bool) {
	switch f := r.URL.Query().Get("format"); f {
	case "csv":
		return true, true
	case "json":
		return false, true
	case "":
	default:
		writeError(w, http.StatusBadRequest, "bad_input", "format is json or csv")
		return false, false
	}
	first, _, _ := strings.Cut(r.Header.Get("Accept"), ",")
	mt, _, err := mime.ParseMediaType(strings.TrimSpace(first))
	return err == nil && mt == "text/csv", true
}

// exportParams reads an export's limit (1 to exportCap, exportCap by default) and offset (0 or more).
func exportParams(w http.ResponseWriter, q url.Values, limit, offset *int) bool {
	*limit = exportCap
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > exportCap {
			writeError(w, http.StatusBadRequest, "bad_input", "an export's limit is 1 to "+strconv.Itoa(exportCap))
			return false
		}
		*limit = n
	}
	if v := q.Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, "bad_input", "offset is 0 or more")
			return false
		}
		*offset = n
	}
	return true
}

// exportPages reads up to limit rows from offset, a page at a time, and how many match in all.
func exportPages[T any](offset, limit int, read func(offset, limit int) ([]T, int, error)) ([]T, int, error) {
	var out []T
	total := 0
	for len(out) < limit {
		n := min(exportPage, limit-len(out))
		page, t, err := read(offset+len(out), n)
		if err != nil {
			return nil, 0, err
		}
		total = t
		out = append(out, page...)
		if len(page) < n {
			break
		}
	}
	return out, total, nil
}

// csvSafe keeps a cell from being taken for a formula by a spreadsheet: one that starts with =, +, -, @,
// a tab or a carriage return gets a single quote in front.
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// csvTime is a time in a cell: RFC 3339 in UTC, empty for none.
func csvTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// csvInt is a number that may be missing.
func csvInt(n *int) string {
	if n == nil {
		return ""
	}
	return strconv.Itoa(*n)
}

func csvInt64(n *int64) string {
	if n == nil {
		return ""
	}
	return strconv.FormatInt(*n, 10)
}

// csvBool is a flag in a cell: true, or empty for false.
func csvBool(b bool) string {
	if b {
		return "true"
	}
	return ""
}

// writeCSV answers with rows under header as the file name-YYYYMMDD-HHMMSS.csv. total is how many rows
// match (-1: not known), truncated whether more matched than the file holds.
func writeCSV(w http.ResponseWriter, name string, header []string, rows [][]string, total int, truncated bool) {
	h := w.Header()
	h.Set("Content-Type", "text/csv; charset=utf-8")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{
		"filename": "beacon-" + name + "-" + time.Now().UTC().Format("20060102-150405") + ".csv"}))
	h.Set("Cache-Control", "no-store")
	h.Set("X-Export-Rows", strconv.Itoa(len(rows)))
	if total >= 0 {
		h.Set("X-Total-Count", strconv.Itoa(total))
	}
	h.Set("X-Export-Truncated", strconv.FormatBool(truncated))
	w.WriteHeader(http.StatusOK)
	c := csv.NewWriter(w)
	c.UseCRLF = true
	_ = c.Write(header)
	for _, row := range rows {
		for i := range row {
			row[i] = csvSafe(row[i])
		}
		_ = c.Write(row)
	}
	c.Flush()
}

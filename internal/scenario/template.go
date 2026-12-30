package scenario

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
)

var placeholder = regexp.MustCompile(`\{\{([^{}]*)\}\}`)

// template is text split around its {{column}} placeholders:
// text[0] column[cols[0]] text[1] column[cols[1]] ... text[len(cols)]
type template struct {
	text []string
	cols []int
}

func parseTemplate(s string, columns []string) (template, error) {
	var t template
	end := 0
	for _, m := range placeholder.FindAllStringSubmatchIndex(s, -1) {
		name := strings.TrimSpace(s[m[2]:m[3]])
		col := slices.Index(columns, name)
		if col < 0 {
			return t, fmt.Errorf("{{%s}} has no matching column in the data file", name)
		}
		t.text = append(t.text, s[end:m[0]])
		t.cols = append(t.cols, col)
		end = m[1]
	}
	t.text = append(t.text, s[end:])
	return t, nil
}

func (t template) fill(row []string, escape func(string) string) string {
	if len(t.cols) == 0 {
		return t.text[0]
	}
	var b strings.Builder
	for i, col := range t.cols {
		b.WriteString(t.text[i])
		value := row[col]
		if escape != nil {
			value = escape(value)
		}
		b.WriteString(value)
	}
	b.WriteString(t.text[len(t.cols)])
	return b.String()
}

// escapeURL makes a value safe in both a path and a query: a space becomes
// %20, because + only means a space in a query.
func escapeURL(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

func readCSV(path string) (columns []string, rows [][]string, err error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	raw = bytes.TrimPrefix(raw, []byte("\ufeff")) // Excel puts a BOM first
	all, err := csv.NewReader(bytes.NewReader(raw)).ReadAll()
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(all) < 2 {
		return nil, nil, fmt.Errorf("%s: needs a header row and at least one data row", path)
	}
	columns = all[0]
	for i := range columns {
		columns[i] = strings.TrimSpace(columns[i])
	}
	return columns, all[1:], nil
}

package scenario

import "fmt"

type Portable struct {
	Requests []Request  `json:"requests"`
	Columns  []string   `json:"columns,omitempty"`
	Rows     [][]string `json:"rows,omitempty"`

	Part  uint64 `json:"part"`
	Parts uint64 `json:"parts"`
}

func (s *Scenario) Portable(part, parts int) *Portable {
	return &Portable{s.Requests, s.columns, s.rows, uint64(part), uint64(parts)}
}

func (p *Portable) Open() (*Scenario, error) {
	for i, row := range p.Rows {
		if len(row) != len(p.Columns) {
			return nil, fmt.Errorf("data row %d has %d values for %d columns", i+1, len(row), len(p.Columns))
		}
	}
	s := &Scenario{Requests: p.Requests, columns: p.Columns, rows: p.Rows, part: p.Part, parts: p.Parts}
	if len(s.columns) > 0 && len(s.rows) == 0 {
		return nil, fmt.Errorf("the scenario has columns but no data rows")
	}
	return s, s.compile()
}

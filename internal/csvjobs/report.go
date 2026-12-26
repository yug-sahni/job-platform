package csvjobs

import (
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
)

const maxGroups = 10_000

// Group is one line of a report.
type Group struct {
	Name  string  `json:"name"`
	Rows  int     `json:"rows"`
	Total float64 `json:"total"`
}

// Report groups the rows by one column and adds up another, such as sales per city.
func Report(file io.Reader, groupBy, sumOf string) ([]Group, error) {
	reader := csv.NewReader(skipBOM(file))

	header, err := readHeader(reader)
	if err != nil {
		return nil, err
	}
	groupColumn := slices.Index(header, groupBy)
	sumColumn := slices.Index(header, sumOf)
	if groupColumn < 0 || sumColumn < 0 {
		return nil, fmt.Errorf("%w: it needs the columns %q and %q", ErrBadFile, groupBy, sumOf)
	}

	groups := map[string]*Group{}
	for {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, readError(err)
		}

		name := strings.TrimSpace(row[groupColumn])
		group := groups[name]
		if group == nil {
			if len(groups) == maxGroups {
				return nil, fmt.Errorf("%w: more than %d groups", ErrBadFile, maxGroups)
			}
			group = &Group{Name: name}
			groups[name] = group
		}
		group.Rows++

		value := strings.TrimSpace(row[sumColumn])
		if value == "" {
			continue // an empty value adds nothing
		}
		number, err := strconv.ParseFloat(value, 64)
		if err != nil || math.IsNaN(number) || math.IsInf(number, 0) {
			line, _ := reader.FieldPos(sumColumn)
			return nil, fmt.Errorf("%w: line %d: %q is not a number", ErrBadFile, line, value)
		}
		group.Total += number
	}

	// A map has no fixed order, so sort the groups by name.
	report := make([]Group, 0, len(groups))
	for _, group := range groups {
		report = append(report, *group)
	}
	slices.SortFunc(report, func(a, b Group) int { return strings.Compare(a.Name, b.Name) })
	return report, nil
}

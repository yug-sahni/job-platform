// Package csvjobs holds the work that each job type does on a CSV file.
package csvjobs

import (
	"bufio"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
)

// ErrBadFile means the file itself is wrong, so trying again will not help.
var ErrBadFile = errors.New("bad CSV")

// Summary describes a CSV file.
type Summary struct {
	Rows    int      `json:"rows"`
	Columns []Column `json:"columns"`
}

// Column describes one column. Numbers is only set if every value is a number.
type Column struct {
	Name    string   `json:"name"`
	Filled  int      `json:"filled"`
	Empty   int      `json:"empty"`
	Numbers *Numbers `json:"numbers,omitempty"`
}

type Numbers struct {
	Min     float64 `json:"min"`
	Max     float64 `json:"max"`
	Average float64 `json:"average"`
}

// Summarize reads a CSV file one row at a time, so big files don't fill memory.
func Summarize(file io.Reader) (Summary, error) {
	reader := csv.NewReader(skipBOM(file))

	header, err := readHeader(reader)
	if err != nil {
		return Summary{}, err
	}

	summary := Summary{Columns: make([]Column, len(header))}
	for i, name := range header {
		summary.Columns[i] = Column{Name: name, Numbers: &Numbers{}}
	}

	for {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return Summary{}, readError(err)
		}
		summary.Rows++
		for i, value := range row {
			summary.Columns[i].add(strings.TrimSpace(value))
		}
	}

	for i := range summary.Columns {
		if summary.Columns[i].Filled == 0 {
			summary.Columns[i].Numbers = nil
		}
	}
	return summary, nil
}

// add counts one value and updates the column's numbers.
func (c *Column) add(value string) {
	if value == "" {
		c.Empty++
		return
	}
	c.Filled++

	if c.Numbers == nil {
		return // an earlier value was not a number
	}
	number, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsNaN(number) || math.IsInf(number, 0) {
		c.Numbers = nil
		return
	}

	n := c.Numbers
	if c.Filled == 1 {
		n.Min, n.Max = number, number
	}
	n.Min = min(n.Min, number)
	n.Max = max(n.Max, number)
	n.Average += (number - n.Average) / float64(c.Filled)
}

// skipBOM drops the invisible mark that Excel puts at the start of CSV files.
func skipBOM(file io.Reader) io.Reader {
	r := bufio.NewReader(file)
	if start, _ := r.Peek(3); string(start) == "\uFEFF" {
		r.Discard(3)
	}
	return r
}

// readHeader reads the first line, which holds the column names.
func readHeader(reader *csv.Reader) ([]string, error) {
	header, err := reader.Read()
	if err == io.EOF {
		return nil, fmt.Errorf("%w: the file is empty", ErrBadFile)
	}
	if err != nil {
		return nil, readError(err)
	}
	for i := range header {
		header[i] = strings.TrimSpace(header[i])
	}
	return header, nil
}

// readError tells a badly written CSV apart from a problem while reading it.
func readError(err error) error {
	var parseError *csv.ParseError
	if errors.As(err, &parseError) {
		return fmt.Errorf("%w: %w", ErrBadFile, err)
	}
	return fmt.Errorf("read file: %w", err)
}

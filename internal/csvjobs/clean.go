package csvjobs

import (
	"crypto/sha256"
	"encoding/csv"
	"fmt"
	"io"
	"strings"
)

// CleanResult says what the clean-up changed.
type CleanResult struct {
	RowsRead      int `json:"rows_read"`
	RowsKept      int `json:"rows_kept"`
	EmptyRows     int `json:"empty_rows"`
	DuplicateRows int `json:"duplicate_rows"`
}

// Clean copies a CSV file without extra spaces, empty rows and duplicate rows.
func Clean(file io.Reader, output io.Writer) (CleanResult, error) {
	reader := csv.NewReader(skipBOM(file))
	writer := csv.NewWriter(output)

	header, err := readHeader(reader)
	if err != nil {
		return CleanResult{}, err
	}
	if err := writer.Write(header); err != nil {
		return CleanResult{}, err
	}

	var result CleanResult
	seen := map[[32]byte]bool{} // a short fingerprint of each row, to save memory
	for {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return CleanResult{}, readError(err)
		}
		result.RowsRead++

		empty := true
		for i := range row {
			row[i] = strings.TrimSpace(row[i])
			empty = empty && row[i] == ""
		}
		if empty {
			result.EmptyRows++
			continue
		}

		fingerprint := sha256.Sum256(fmt.Appendf(nil, "%q", row))
		if seen[fingerprint] {
			result.DuplicateRows++
			continue
		}
		seen[fingerprint] = true

		if err := writer.Write(row); err != nil {
			return CleanResult{}, err
		}
		result.RowsKept++
	}
	writer.Flush()
	return result, writer.Error()
}

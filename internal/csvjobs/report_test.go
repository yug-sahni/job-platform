package csvjobs

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestReport(t *testing.T) {
	input := "city,amount\nPune,5\nDelhi,10\nPune,2.5\nDelhi,\n"

	got, err := Report(strings.NewReader(input), "city", "amount")
	if err != nil {
		t.Fatal(err)
	}
	want := []Group{
		{Name: "Delhi", Rows: 2, Total: 10},
		{Name: "Pune", Rows: 2, Total: 7.5},
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestReportRejectsBadFiles(t *testing.T) {
	tests := map[string]string{
		"empty file":     "",
		"missing column": "city,price\nPune,5\n",
		"not a number":   "city,amount\nPune,five\n",
	}
	for name, input := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := Report(strings.NewReader(input), "city", "amount")
			if !errors.Is(err, ErrBadFile) {
				t.Errorf("got error %v, want ErrBadFile", err)
			}
		})
	}
}

func TestClean(t *testing.T) {
	input := "city,amount\n Delhi ,10\nDelhi,10\n,\nPune,\"1,5\"\n"

	var output strings.Builder
	result, err := Clean(strings.NewReader(input), &output)
	if err != nil {
		t.Fatal(err)
	}
	if want := "city,amount\nDelhi,10\nPune,\"1,5\"\n"; output.String() != want {
		t.Errorf("got file %q, want %q", output.String(), want)
	}
	if want := (CleanResult{RowsRead: 4, RowsKept: 2, EmptyRows: 1, DuplicateRows: 1}); result != want {
		t.Errorf("got %+v, want %+v", result, want)
	}
}

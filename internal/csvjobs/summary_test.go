package csvjobs

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestSummarize(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "numbers and text",
			input: "city,amount\nDelhi,10\nPune,20\n",
			want:  `{"rows":2,"columns":[{"name":"city","filled":2,"empty":0},{"name":"amount","filled":2,"empty":0,"numbers":{"min":10,"max":20,"average":15}}]}`,
		},
		{
			name:  "empty values are counted and skipped",
			input: "id,amount\n1,\n2,-4\n",
			want:  `{"rows":2,"columns":[{"name":"id","filled":2,"empty":0,"numbers":{"min":1,"max":2,"average":1.5}},{"name":"amount","filled":1,"empty":1,"numbers":{"min":-4,"max":-4,"average":-4}}]}`,
		},
		{
			name:  "NaN is text, not a number",
			input: "amount\n5\nNaN\n",
			want:  `{"rows":2,"columns":[{"name":"amount","filled":2,"empty":0}]}`,
		},
		{
			name:  "header only, saved by Excel",
			input: "\uFEFFcity\n",
			want:  `{"rows":0,"columns":[{"name":"city","filled":0,"empty":0}]}`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			summary, err := Summarize(strings.NewReader(test.input))
			if err != nil {
				t.Fatal(err)
			}
			got, err := json.Marshal(summary)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != test.want {
				t.Errorf("\ngot  %s\nwant %s", got, test.want)
			}
		})
	}
}

func TestSummarizeRejectsBadFiles(t *testing.T) {
	tests := map[string]string{
		"empty file":       "",
		"row too short":    "a,b\n1\n",
		"quote not closed": "a,b\n\"1,2\n",
	}
	for name, input := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := Summarize(strings.NewReader(input))
			if !errors.Is(err, ErrBadFile) {
				t.Errorf("got error %v, want ErrBadFile", err)
			}
		})
	}
}

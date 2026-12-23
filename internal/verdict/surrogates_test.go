package verdict

import (
	"strings"
	"testing"
)

func TestExpectationsJSONSurrogates(t *testing.T) {
	const file = `{"expectations":[{"rule":"Up \ud83d\udea8","budget":{"week":5}}]}`
	e, err := ReadExpectations(strings.NewReader(file))
	if err != nil || len(e.Expectations) != 1 || e.Expectations[0].Rule != "Up 🚨" {
		t.Fatalf("%+v %v", e, err)
	}
	out, err := TakeIn([]byte(file), []Expectation{{Rule: "Down", Budget: e.Expectations[0].Budget}})
	if err != nil {
		t.Fatal(err)
	}
	if e, err = ReadExpectations(strings.NewReader(string(out))); err != nil || len(e.Expectations) != 2 || e.Expectations[0].Rule != "Up 🚨" {
		t.Errorf("%s %v", out, err)
	}
}

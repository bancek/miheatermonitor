package xiaomi

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestPropSetJSON(t *testing.T) {
	cases := []struct {
		name string
		prop PropSet
		want string
	}{
		{
			name: "bool",
			prop: PropSet{DID: "d", SIID: 2, PIID: 1, Value: true},
			want: `{"did":"d","siid":2,"piid":1,"value":true}`,
		},
		{
			name: "float",
			prop: PropSet{DID: "d", SIID: 2, PIID: 5, Value: 20.5},
			want: `{"did":"d","siid":2,"piid":5,"value":20.5}`,
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			data, err := json.Marshal(test.prop)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != test.want {
				t.Fatalf("json = %s, want %s", data, test.want)
			}
		})
	}
}

func TestValidateSetResults(t *testing.T) {
	props := []PropSet{{DID: "d", SIID: 2, PIID: 1}}
	zero := 0
	rejected := -704042011

	cases := []struct {
		name    string
		results []SetResult
		wantErr bool
	}{
		{"empty", nil, false},
		{"code zero", []SetResult{{DID: "d", SIID: 2, PIID: 1, Code: &zero}}, false},
		{"missing code", []SetResult{{DID: "d", SIID: 2, PIID: 1}}, false},
		{"non-zero code", []SetResult{{SIID: 2, PIID: 1, Code: &rejected}}, true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			err := validateSetResults(props, test.results)
			if test.wantErr && err == nil {
				t.Fatal("expected an error")
			}
			if !test.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestValidateSetResultsUsesRequestDID(t *testing.T) {
	props := []PropSet{{DID: "device", SIID: 2, PIID: 5}}
	rejected := 1

	err := validateSetResults(props, []SetResult{{SIID: 2, PIID: 5, Code: &rejected}})
	var propErr *PropError
	if !errors.As(err, &propErr) {
		t.Fatalf("error = %v, want *PropError", err)
	}
	if propErr.DID != "device" || propErr.SIID != 2 || propErr.PIID != 5 || propErr.Code != 1 {
		t.Fatalf("unexpected PropError: %+v", propErr)
	}
}

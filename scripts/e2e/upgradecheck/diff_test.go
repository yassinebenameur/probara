package main

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestDiff(t *testing.T) {
	const old = `{"id":"a","tags":["x"],"config":{"port":1,"password":"***"},"updated_at":"1"}`
	tests := map[string]struct {
		now  string
		want []string
	}{
		"unchanged":       {old, nil},
		"added field":     {`{"id":"a","tags":["x"],"config":{"port":1,"password":"***","new":2},"updated_at":"1","extra":null}`, nil},
		"ignored field":   {`{"id":"a","tags":["x"],"config":{"port":1,"password":"***"},"updated_at":"2"}`, nil},
		"changed value":   {`{"id":"a","tags":["x"],"config":{"port":2,"password":"***"},"updated_at":"1"}`, []string{`$.config.port: was 1, now 2`}},
		"dropped field":   {`{"id":"a","tags":["x"],"config":{"port":1},"updated_at":"1"}`, []string{`$.config.password: was "***", now missing`}},
		"lost list entry": {`{"id":"a","tags":[],"config":{"port":1,"password":"***"},"updated_at":"1"}`, []string{`$.tags: had 1 entries, now 0`}},
		"changed type":    {`{"id":"a","tags":null,"config":[],"updated_at":"1"}`, []string{`$.config: was an object, now []`, `$.tags: was a list, now null`}},
	}
	var before any
	if err := json.Unmarshal([]byte(old), &before); err != nil {
		t.Fatal(err)
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var now any
			if err := json.Unmarshal([]byte(tt.now), &now); err != nil {
				t.Fatal(err)
			}
			if got := diff("$", before, now, map[string]bool{"updated_at": true}); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("diff = %q, want %q", got, tt.want)
			}
		})
	}
}

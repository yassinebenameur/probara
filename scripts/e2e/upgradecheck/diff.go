package main

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
)

// diff lists where got no longer says what want said. Only want's fields are
// compared: a newer release may add fields, never change or drop one. ignore
// holds field names skipped at any depth.
func diff(path string, want, got any, ignore map[string]bool) []string {
	switch want := want.(type) {
	case map[string]any:
		object, ok := got.(map[string]any)
		if !ok {
			return []string{fmt.Sprintf("%s: was an object, now %s", path, show(got))}
		}
		keys := make([]string, 0, len(want))
		for key := range want {
			if !ignore[key] {
				keys = append(keys, key)
			}
		}
		sort.Strings(keys)
		var out []string
		for _, key := range keys {
			value, present := object[key]
			if !present {
				out = append(out, fmt.Sprintf("%s.%s: was %s, now missing", path, key, show(want[key])))
				continue
			}
			out = append(out, diff(path+"."+key, want[key], value, ignore)...)
		}
		return out
	case []any:
		list, ok := got.([]any)
		if !ok {
			return []string{fmt.Sprintf("%s: was a list, now %s", path, show(got))}
		}
		if len(want) != len(list) {
			return []string{fmt.Sprintf("%s: had %d entries, now %d", path, len(want), len(list))}
		}
		var out []string
		for i := range want {
			out = append(out, diff(fmt.Sprintf("%s[%d]", path, i), want[i], list[i], ignore)...)
		}
		return out
	}
	if reflect.DeepEqual(want, got) {
		return nil
	}
	return []string{fmt.Sprintf("%s: was %s, now %s", path, show(want), show(got))}
}

func show(value any) string {
	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}
	return truncate(string(raw), 160)
}

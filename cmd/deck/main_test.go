package main

import (
	"go/parser"
	"go/token"
	"testing"
)

// The release image is FROM scratch; without the embedded database every TZID falls back to UTC.
// Loading a zone here would prove nothing, because test machines have their own database.
func TestBinaryEmbedsTimeZones(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "main.go", nil, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	for _, imp := range f.Imports {
		if imp.Path.Value == `"time/tzdata"` {
			return
		}
	}
	t.Fatal(`main.go must import _ "time/tzdata"`)
}

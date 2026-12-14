package view

import (
	"reflect"
	"testing"
)

// Links from facts never repeat what the index already shows between the same two files.
func TestNotShown(t *testing.T) {
	index := []CodeLink{
		{From: "s:a.go#main", To: "s:b.go#Server.Get", Kind: "rpc"},
		{From: "s:a.go#run", To: "s:c.go#helper", Kind: "call"},
	}
	facts := []CodeLink{
		{From: "s:a.go#main", To: "s:b.go#Server", Kind: "grpc"}, // shown by the rpc link
		{From: "s:a.go#main", To: "f:d.go", Kind: "grpc"},        // no indexed rpc into d.go
		{From: "f:a.go", To: "f:c.go", Kind: "import"},           // shown by the call
		{From: "f:a.go", To: "f:b.go", Kind: "import"},           // the rpc isn't an in-process use
		{From: "f:a.go", To: "f:e.go", Kind: "import"},
	}
	var got []string
	for _, l := range notShown(facts, index) {
		got = append(got, l.Kind+" "+l.From+" "+l.To)
	}
	want := []string{"grpc s:a.go#main f:d.go", "import f:a.go f:b.go", "import f:a.go f:e.go"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

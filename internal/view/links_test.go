package view

import (
	"reflect"
	"testing"
)

// Links from facts never repeat what the index already shows: a gRPC client whose file already calls that service
// (wherever the index lands), or an import whose file already calls into the imported one.
func TestNotShown(t *testing.T) {
	index := []CodeLink{
		{From: "s:a.go#main", To: "s:b.go#Server.Get", Kind: "rpc", Labels: []string{"Shop.Get"}},
		{From: "s:a.go#run", To: "s:c.go#helper", Kind: "call"},
	}
	facts := []CodeLink{
		{From: "s:a.go#main", To: "s:b.go#Server", Kind: "grpc", Labels: []string{"Shop"}}, // shown by the rpc link
		{From: "s:a.go#run", To: "f:main.go", Kind: "grpc", Labels: []string{"Shop"}},      // the same service, served elsewhere
		{From: "s:a.go#main", To: "f:d.go", Kind: "grpc", Labels: []string{"Other"}},       // no indexed call to Other
		{From: "f:a.go", To: "f:c.go", Kind: "import"},                                     // shown by the call
		{From: "f:a.go", To: "f:b.go", Kind: "import"},                                     // the rpc isn't an in-process use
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

func TestRouteMatches(t *testing.T) {
	for _, c := range []struct {
		route, call string
		want        bool
	}{
		{"GET,HEAD /cart", "GET /cart", true},
		{"POST /cart", "GET /cart", false},
		{"/cart", "POST /cart", true},
		{"GET,HEAD /product/{id}", "GET /product/", true},
		{"GET,HEAD /product/{id}", "GET /product/OLJCESPC7Z", true},
		{"GET,HEAD /product/{id}", "GET /product", false},
		{"GET /", "GET /", true},
		{"GET /", "GET /cart", false},
		{"POST /cart/empty", "POST /cart/empty", true},
		{"POST /cart", "POST /cart/empty", false},
	} {
		if got := routeMatches(c.route, c.call); got != c.want {
			t.Errorf("routeMatches(%q, %q) = %v", c.route, c.call, got)
		}
	}
}

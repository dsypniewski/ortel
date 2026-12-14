package index

import "testing"

func TestLibrary(t *testing.T) {
	for sym, want := range map[string]string{
		"scip-go gomod cloud.google.com/go/profiler v0.4.0 `cloud.google.com/go/profiler`/Start().": "cloud.google.com/go/profiler",
		"scip-python python grpcio 1.66.1 `grpc._channel`/Channel#":                                 "grpcio",
		"scip-python python python-stdlib 3.11 `os.path`/join().":                                   "os.path",
		"scip-typescript npm @grpc/grpc-js 1.12.2 src/`client.d.ts`/Client#":                        "@grpc/grpc-js",
		"scip-dotnet nuget Grpc.Core.Api 2.66.0 Grpc/Core/Status#":                                  "Grpc.Core.Api",
	} {
		if u := library(sym); u == nil || u.Lib != want {
			t.Errorf("library(%q) = %+v, want %s", sym, u, want)
		}
	}
}

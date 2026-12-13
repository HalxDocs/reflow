package main

import (
	"testing"

	"github.com/HalxDocs/reflow/internal/connectors"
)

func TestConnectorsKeyType(t *testing.T) {
	cases := map[string]connectors.KeyType{
		"text":    connectors.KeyTypeText,
		"TEXT":    connectors.KeyTypeInteger, // documented values are lowercase
		"integer": connectors.KeyTypeInteger,
		"":        connectors.KeyTypeInteger,
		"uuid":    connectors.KeyTypeInteger,
	}
	for in, want := range cases {
		if got := connectorsKeyType(in); got != want {
			t.Fatalf("connectorsKeyType(%q) = %q, want %q", in, got, want)
		}
	}
}

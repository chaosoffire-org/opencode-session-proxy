//go:build tools

// Package tools pins Cobra's optional documentation dependencies. The proxy
// does not import these packages; the tools build tag keeps their versions in
// go.mod without linking them into the binary. The go.mod exclude for yaml
// v3.0.4 drops Cobra's stale test-only check.v1 graph node; the tools import
// selects yaml v3.0.6, which has no dependencies.
package tools

import (
	_ "github.com/cpuguy83/go-md2man/v2/md2man"
	_ "go.yaml.in/yaml/v3"
)

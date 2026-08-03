module github.com/mentesan/peart

// The method and wildcard patterns of net/http.ServeMux require 1.22, which is why no third party
// router is a dependency here.
go 1.26

require (
	github.com/yuin/goldmark v1.7.17
	gopkg.in/yaml.v3 v3.0.1
)

// Test only. The corpus suite parses rendered output the way a browser would, instead of matching
// patterns against it: a string check for an event handler attribute fires on correctly escaped
// text and would fail a working implementation.
require golang.org/x/net v0.33.0

// Versions above are placeholders to be resolved by `go mod tidy`. Every one of them is a
// dependency of a security product, so each addition needs justification in the PR.

//go:build go1.27 && !http2legacy

package conn

// From Go 1.27 on, golang.org/x/net/http2 hands HTTP/2 to net/http unless it
// is built with the http2legacy tag. net/http then serves the connection
// itself and never calls the TLSNextProto["h2"] hook, so the frame tee sees
// nothing and every HTTP/2 fingerprint and header order is lost. This file
// stops such a build from compiling.
//
// Build with: go build -tags http2legacy ./...
var _ = buildWithTheHTTP2LegacyTag

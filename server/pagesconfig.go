package main

import (
	"fmt"
	"log"
	"net/url"
	"os"
	"strings"
)

// Where the public pages are served: FAASBOX_PAGES_URL read once at startup,
// checked, normalised, and said in the startup output. pages.go serves them;
// this file only says where, and whether at all.

// pagesURLEnv names the origin the public pages are served on.
const pagesURLEnv = "FAASBOX_PAGES_URL"

// pagesConfig is where the public pages are served, derived once at startup.
type pagesConfig struct {
	// Origin is scheme://host, with the default port of the scheme removed. It
	// is what the editor is told, to build the public URL of a function.
	Origin string
	// Host is the Host header a request to Origin carries.
	Host string
}

// maxPagesHostLen is the longest host a pages origin may carry: the 253
// characters of a DNS name, and a port. Nothing longer can be reached, and the
// origin is written into the instructions of the MCP server, which a client cuts
// past a length: TestMCPInstructionsFitTheClientLimit measures them on this one.
const maxPagesHostLen = 253 + len(":65535")

// noPages is the configuration of an instance that serves no page.
var noPages = pagesConfig{}

// pagesConfigFromEnv reads FAASBOX_PAGES_URL. The error is the reason the pages
// will not be served, worded for whoever reads the startup output. A showcase
// reads it the same way: what it does with the pages is mountPages' business.
func pagesConfigFromEnv() (pagesConfig, error) {
	return parsePagesURL(os.Getenv(pagesURLEnv), os.Getenv(publicURLEnv))
}

// parsePagesURL turns the configured origin into a pages configuration, or
// says why it cannot. publicRaw is FAASBOX_PUBLIC_URL, read for one check only:
// the pages must not share the editor's host.
//
// The bare-origin rule is the shared one (parseBareOrigin). OAuth's rule on
// http:// is not applied: the pages are not OAuth, and pages.localhost — the
// natural host in development — is not a loopback name to isLoopbackHost.
func parsePagesURL(raw, publicRaw string) (pagesConfig, error) {
	u, err := parseBareOrigin(pagesURLEnv, raw)
	if err != nil {
		return noPages, err
	}
	host := withoutDefaultPort(u)
	if len(host) > maxPagesHostLen {
		return noPages, fmt.Errorf("%s carries a host of %d characters; a name and its port hold in %d",
			pagesURLEnv, len(host), maxPagesHostLen)
	}

	// Compared on the same normalisation, so https://x and https://x:443 are the
	// one host they are. A FAASBOX_PUBLIC_URL that does not parse compares with
	// nothing: OAuth says why at its own startup line.
	if public, err := parseBareOrigin(publicURLEnv, publicRaw); err == nil &&
		strings.EqualFold(host, withoutDefaultPort(public)) {
		return noPages, fmt.Errorf(
			"%s=%q has the host of %s; the pages need a host of their own, or a page could read the editor's session",
			pagesURLEnv, strings.TrimSpace(raw), publicURLEnv)
	}

	return pagesConfig{Origin: u.Scheme + "://" + host, Host: host}, nil
}

// withoutDefaultPort returns the host of an origin, its port dropped when it is
// the default of the scheme. A browser never sends https://x:443 as Host:
// x:443, so a host kept in that form would match no request at all.
func withoutDefaultPort(u *url.URL) string {
	port := u.Port()
	if (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80") {
		return strings.TrimSuffix(u.Host, ":"+port)
	}
	return u.Host
}

// reportPagesDisabled says at startup why no page is served. Standard logger,
// for the reason reportOAuthDisabled gives.
func reportPagesDisabled(reason error) {
	log.Printf("faasbox: public pages are disabled — %v. /f/ answers 404.", reason)
}

// reportPagesEnabled says where they are.
func reportPagesEnabled(cfg pagesConfig) {
	log.Printf("faasbox: public pages are served on %s/f/{idOrName}", cfg.Origin)
}

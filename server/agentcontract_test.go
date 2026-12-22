package main

import (
	"strings"
	"testing"
)

// contractMarkers pins the six points of the writing contract, plus the two the
// opening paragraph carries, so a rewrite that drops one is caught rather than
// merely reformatted.
//
// Both readers are held to the same list — the MCP instructions and the guide
// at /llms.txt — because they teach the same contract. They differ by the sixth
// point only, and each form of it carries the last two markers.
var contractMarkers = []string{
	"bun:sqlite",                // the folder is a function's own, and holds a database
	"import.meta.dir",           // where a path into it is built from
	"from outside",              // files can be put there, and live on the disk only
	"stdin", "stdout", "stderr", // execution contract
	"envelope",       // what stdin actually carries
	"triggerName",    // and what tells two schedules apart
	"x-api-key",      // the headers a function never sees
	"hyphens",        // naming rule
	"1048576",        // size caps
	"background",     // installs do not finish with the write
	"day-of-week",    // cron expression
	"startup",        // the second kind of trigger
	"/f/{idOrName}",  // the third, which publishes the function
	"bodyEncoding",   // and the envelope its answer takes, bytes included
	"public/",        // and the folder of files it publishes with it
	"signed in with", // and who signed in to its page
	"1439",           // and the bound on its delay
	"Europe/Paris",   // the zone an expression is read in
	"empty object",   // plainEnv erases
	"do not patch",   // a write replaces
}

// TestWritingContractNamesNoTransport covers what makes the contract shareable:
// nothing in it speaks of a tool, a route or a sentence only one reader can act
// on. An agent reading the guide was told "an invocation you ask for" carries
// the MCP envelope, which its own POST /invoke does not produce.
//
// PUT alone is not banned: point 5 names the methods a visitor calls a public
// page with, PUT among them. What is banned is PUT as the agent's own verb, in
// the phrasings the guide's sixth point gives it.
func TestWritingContractNamesNoTransport(t *testing.T) {
	for _, phrase := range []string{"These tools", "update_function", "invoke_function", "PUT replaces", "PUT the whole", "you ask for"} {
		if strings.Contains(writingContract, phrase) {
			t.Errorf("the shared contract says %q, which belongs to one transport", phrase)
		}
	}
}

// TestWritingContractSaysWhatARoutePublishes covers the sentences an agent
// cannot guess: the methods that reach a published function and the one that
// never does, the envelope its answer takes — bytes that are not text included —
// the folder goes out with the function, a site is declared by disabling the
// script and then takes no write, its index.html takes the script's readers,
// all of it is public, and a link starting with "/" leaves the site — which is
// what a site generator writes by default.
func TestWritingContractSaysWhatARoutePublishes(t *testing.T) {
	contract := strings.Join(strings.Fields(writingContract), " ")
	point := contract[strings.Index(contract, " 5. "):]
	for _, want := range []string{
		"GET, HEAD, POST, PUT, PATCH or DELETE",
		"OPTIONS never reaches it",
		"nothing else",
		`"bodyEncoding": "base64"`,
		"from 200 to 599",
		"publishes the function's public/ folder",
		"public/index.html answers at /f/{idOrName}/ itself",
		`declared with "scriptDisabled": true and needs no script`,
		"an empty script is refused while the script is enabled",
		"GET and HEAD get that page, with or without the trailing slash",
		"the script only answers the other methods",
		"those other methods answer 404",
		"Everything under public/ is readable by anyone",
		"never put a secret",
		"Link between files with relative paths",
	} {
		if !strings.Contains(point, want) {
			t.Errorf("point 5 does not say %q", want)
		}
	}
}

// TestPagesParagraph covers the closing paragraph both readers end on. The
// address carries its trailing slash, the one spelling that is right for a site
// and for a function alike.
func TestPagesParagraph(t *testing.T) {
	with := pagesParagraph(pagesConfig{Origin: "https://pages.example.com", Host: "pages.example.com"})
	if !strings.Contains(with, "https://pages.example.com/f/{idOrName}/") {
		t.Errorf("the paragraph does not give the public address of a page:\n%s", with)
	}

	without := pagesParagraph(noPages)
	if !strings.Contains(without, "serves no public page") || strings.Contains(without, "/f/{idOrName}") {
		t.Errorf("the paragraph of an instance without pages does not say so:\n%s", without)
	}
}

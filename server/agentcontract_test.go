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
	"public/",        // and the folder of files it publishes with it
	"signed in with", // and who signed in to its page
	"1439",           // and the bound on its delay
	"Europe/Paris",   // the zone an expression is read in
	"empty object",   // plainEnv erases
	"do not patch",   // a write replaces
}

// clientLimit is where Claude Code cuts the instructions of an MCP server, and
// the description of a tool it loads upfront, unless its user raised it:
// https://code.claude.com/docs/en/mcp. All the agent sees of the rest is a mark
// saying there was one.
const clientLimit = 4096

// testOperatorNote is the note the tests of its two readers serve: a sentence
// and an address, which is what the variable is for.
const testOperatorNote = "House rules for this instance are at https://example.com/rules.txt: read them first."

// TestWritingContractNamesNoTransport covers what makes the contract shareable,
// in both of its texts: nothing in them speaks of a tool, a route or a sentence
// only one reader can act on. An agent reading the guide was told "an invocation you ask for" carries
// the MCP envelope, which its own POST /invoke does not produce.
//
// PUT alone is not banned: routeContract names the methods a visitor calls a
// public page with, PUT among them. What is banned is PUT as the agent's own
// verb, in the phrasings the guide's sixth point gives it.
func TestWritingContractNamesNoTransport(t *testing.T) {
	for name, text := range map[string]string{"writingContract": writingContract, "routeContract": routeContract} {
		for _, phrase := range []string{"These tools", "update_function", "invoke_function", "PUT replaces", "PUT the whole", "you ask for"} {
			if strings.Contains(text, phrase) {
				t.Errorf("%s says %q, which belongs to one transport", name, phrase)
			}
		}
	}
}

// TestWritingContractPointsAtTheRouteContract covers what is left of a route in
// point 5: enough not to publish by accident, to know a bare result is refused
// there, and to find the rest by the words it opens on.
func TestWritingContractPointsAtTheRouteContract(t *testing.T) {
	contract := strings.Join(strings.Fields(writingContract), " ")
	point := contract[strings.Index(contract, " 5. "):]
	for _, want := range []string{
		"anyone, without a key",
		"every file of its public/ folder",
		"only when the user asked for a public endpoint",
		`follow "What a route publishes"`,
		"stdout must then be a response envelope, or the caller gets a 502",
	} {
		if !strings.Contains(point, want) {
			t.Errorf("point 5 does not say %q", want)
		}
	}
	if !strings.HasPrefix(routeContract, "What a route publishes.") {
		t.Error("the route contract does not open on the words point 5 sends the agent to")
	}
}

// TestRouteContractSaysWhatARoutePublishes covers the sentences an agent
// cannot guess: the methods that reach a published function and the one that
// never does, the envelope its answer takes — bytes that are not text included —
// the folder goes out with the function, a site is declared by disabling the
// script and then takes no write, its index.html takes the script's readers,
// all of it is public, and a link starting with "/" leaves the site — which is
// what a site generator writes by default.
func TestRouteContractSaysWhatARoutePublishes(t *testing.T) {
	contract := strings.Join(strings.Fields(routeContract), " ")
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
		if !strings.Contains(contract, want) {
			t.Errorf("the route contract does not say %q", want)
		}
	}
}

// TestOperatorParagraph covers the opening both readers put ahead of the
// contract: announced as the operator's, closed by an empty line, and absent —
// not empty — when there is no note.
func TestOperatorParagraph(t *testing.T) {
	want := "Note from the operator of this instance: " + testOperatorNote + "\n\n"
	if got := operatorParagraph(testOperatorNote); got != want {
		t.Errorf("operatorParagraph() = %q, want %q", got, want)
	}
	if got := operatorParagraph(""); got != "" {
		t.Errorf("operatorParagraph(\"\") = %q, want nothing", got)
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

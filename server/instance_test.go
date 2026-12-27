package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tests"
)

// TestInstancePublishesTheModeInDemoMode covers what the sign-in form reads.
func TestInstancePublishesTheModeInDemoMode(t *testing.T) {
	app := demoApp(t)
	s := demoScenario(app, demoOn, tests.ApiScenario{
		Name:           "the instance route in demo mode",
		Method:         http.MethodGet,
		URL:            "/api/faasbox/instance",
		ExpectedStatus: 200,
		ExpectedContent: []string{
			`"demoMode":true`,
			`"email":"demo@faasbox.net"`,
			`"password":"demo"`,
			`"name":""`,
		},
		ExpectedEvents: map[string]int{"*": 0},
		AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
			assertNoStore(t, res)
		},
	})
	s.Test(t)
}

// TestInstanceHidesTheCredentialsOutsideDemoMode is the guard that matters: the
// two variables may be set on an instance where the flag is not, and the route
// must not publish them there.
func TestInstanceHidesTheCredentialsOutsideDemoMode(t *testing.T) {
	app := demoApp(t)
	s := demoScenario(app, demoSettings{Email: "demo@faasbox.net", Password: "demo"}, tests.ApiScenario{
		Name:               "the instance route on a normal instance",
		Method:             http.MethodGet,
		URL:                "/api/faasbox/instance",
		ExpectedStatus:     200,
		ExpectedContent:    []string{`"demoMode":false`, `"name":""`},
		NotExpectedContent: []string{`"email"`, `"password"`, "demo@faasbox.net"},
		ExpectedEvents:     map[string]int{"*": 0},
		AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
			assertNoStore(t, res)
		},
	})
	s.Test(t)
}

// TestInstancePublishesTheName covers the field the editor header reads. It is
// rendered on a normal instance, which is the case the credentials are not:
// a label is not a secret, and the client is spared a missing-value case.
func TestInstancePublishesTheName(t *testing.T) {
	app := demoApp(t)
	s := namedInstanceScenario(app, demoSettings{}, "toto", tests.ApiScenario{
		Name:               "the instance route on a named instance",
		Method:             http.MethodGet,
		URL:                "/api/faasbox/instance",
		ExpectedStatus:     200,
		ExpectedContent:    []string{`"demoMode":false`, `"name":"toto"`},
		NotExpectedContent: []string{`"email"`, `"password"`},
		ExpectedEvents:     map[string]int{"*": 0},
		AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
			assertNoStore(t, res)
		},
	})
	s.Test(t)
}

// TestInstancePublishesTheNameInDemoMode pins that the two facets are
// independent: a showcase can be named like any other instance.
func TestInstancePublishesTheNameInDemoMode(t *testing.T) {
	app := demoApp(t)
	s := namedInstanceScenario(app, demoOn, "toto", tests.ApiScenario{
		Name:           "the instance route on a named showcase",
		Method:         http.MethodGet,
		URL:            "/api/faasbox/instance",
		ExpectedStatus: 200,
		ExpectedContent: []string{
			`"demoMode":true`,
			`"name":"toto"`,
			`"email":"demo@faasbox.net"`,
		},
		ExpectedEvents: map[string]int{"*": 0},
		AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
			assertNoStore(t, res)
		},
	})
	s.Test(t)
}

// TestInstanceNameFromEnv locks the reading policy: the value when it is
// acceptable, the empty string when it is not, and never an error — this
// variable never stops the server.
func TestInstanceNameFromEnv(t *testing.T) {
	cases := []struct {
		name  string
		set   bool
		value string
		want  string
	}{
		{"Unset is unnamed", false, "", ""},
		{"Empty is unnamed", true, "", ""},
		{"A plain name is kept", true, "toto", "toto"},
		{"Digits and capitals are kept", true, "Box42", "Box42"},
		{"Dot, hyphen and underscore are kept", true, "my.box_1-a", "my.box_1-a"},
		{"A leading separator is kept", true, "-toto", "-toto"},
		{"A trailing separator is kept", true, "toto.", "toto."},
		{"Thirty-two characters are kept", true, strings.Repeat("a", 32), strings.Repeat("a", 32)},
		{"Thirty-three characters are refused", true, strings.Repeat("a", 33), ""},
		{"A space is refused", true, "to to", ""},
		{"Padding is refused, not trimmed", true, " toto ", ""},
		{"A slash is refused", true, "prod/box", ""},
		{"A colon is refused", true, "prod:box", ""},
		{"An accent is refused", true, "boîte", ""},
		{"Markup is refused", true, "<b>x</b>", ""},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			if tt.set {
				t.Setenv(instanceNameEnv, tt.value)
			}
			if got := instanceNameFromEnv(); got != tt.want {
				t.Errorf("instanceNameFromEnv() with %s=%q = %q, want %q",
					instanceNameEnv, tt.value, got, tt.want)
			}
		})
	}
}

// TestInstanceNameRefusalIsLogged pins that a refused value does not vanish
// silently: the only trace an operator gets is this line, so it has to name the
// variable and show what was refused.
func TestInstanceNameRefusalIsLogged(t *testing.T) {
	out := captureLog(t)

	t.Setenv(instanceNameEnv, "to to")
	if got := instanceNameFromEnv(); got != "" {
		t.Fatalf("instanceNameFromEnv() = %q, want an unnamed instance", got)
	}

	line := out.String()
	for _, want := range []string{instanceNameEnv, `"to to"`} {
		if !strings.Contains(line, want) {
			t.Errorf("log line %q does not carry %q", line, want)
		}
	}
}

// TestOperatorNoteFromEnv locks the reading policy: the value as it stands when
// it holds on a line and fits, nothing at all when it does not — never a part of
// it. An absent or empty variable is not a refusal, and logs nothing.
func TestOperatorNoteFromEnv(t *testing.T) {
	full := strings.Repeat("a", maxOperatorNoteLen)
	cases := []struct {
		name  string
		set   bool
		value string
		kept  bool
		// reason is what the log line has to say, empty when none is expected.
		reason string
	}{
		{"Unset is no note", false, "", false, ""},
		{"Empty is no note", true, "", false, ""},
		{"A sentence with an address is kept", true, testOperatorNote, true, ""},
		{"Three hundred characters are kept", true, full, true, ""},
		{"Three hundred and one are refused", true, full + "a", false, "longer than 300 characters (301 characters)"},
		{"Accents are kept", true, "Règles de la maison : à lire d’abord.", true, ""},
		{"Accents count as characters, not bytes", true, strings.Repeat("é", maxOperatorNoteLen), true, ""},
		{"An emoji counts for two, as in the client", true, strings.Repeat("🙂", maxOperatorNoteLen/2) + "a", false, "(301 characters)"},
		{"Padding is kept, not trimmed", true, " note ", true, ""},
		{"A line break is refused", true, "one\ntwo", false, "line break"},
		{"A trailing line break is refused, not trimmed", true, "one\n", false, "line break"},
		{"A Unicode line separator is refused", true, "one\u2028two", false, "line break"},
		{"A tab is refused", true, "one\ttwo", false, "a tab"},
		{"A control character is refused", true, "one\x1b[31mtwo", false, "control"},
		{"An invisible character is refused", true, "one\u200btwo", false, "invisible"},
		{"Spaces alone are refused", true, "   ", false, "nothing but spaces (3 characters)"},
		{"No-break spaces alone are refused", true, "\u00a0\u00a0", false, "nothing but spaces"},
		{"Broken UTF-8 is refused", true, "one\xfftwo", false, "not valid UTF-8 (7 characters)"},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			out := captureLog(t)
			if tt.set {
				t.Setenv(operatorNoteEnv, tt.value)
			}

			want := ""
			if tt.kept {
				want = tt.value
			}
			if got := operatorNoteFromEnv(); got != want {
				t.Errorf("operatorNoteFromEnv() with %s=%q = %q, want %q", operatorNoteEnv, tt.value, got, want)
			}

			line := out.String()
			if tt.reason == "" {
				if line != "" {
					t.Errorf("a value that is not refused logged %q", line)
				}
				return
			}
			if !strings.Contains(line, operatorNoteEnv) || !strings.Contains(line, tt.reason) {
				t.Errorf("log line %q does not name %s and say %q", line, operatorNoteEnv, tt.reason)
			}
			if strings.Count(line, "\n") != 1 {
				t.Errorf("the refusal takes more than one line: %q", line)
			}
		})
	}
}

// TestOperatorNoteRefusalKeepsTheValueOut covers what sets this refusal apart
// from the name's: the line says why and how long, and never what. A refused
// value may be a secret pasted in the wrong variable.
func TestOperatorNoteRefusalKeepsTheValueOut(t *testing.T) {
	for name, value := range map[string]string{
		"too long":     strings.Repeat("s3cret", 60),
		"line break":   "s3cret\ns3cret",
		"broken UTF-8": "s3cret\xff",
	} {
		t.Run(name, func(t *testing.T) {
			out := captureLog(t)
			t.Setenv(operatorNoteEnv, value)
			if got := operatorNoteFromEnv(); got != "" {
				t.Fatalf("operatorNoteFromEnv() = %q, want no note", got)
			}
			if line := out.String(); line == "" || strings.Contains(line, "s3cret") {
				t.Errorf("log line %q is empty or prints the refused value", line)
			}
		})
	}
}

// TestInstanceDoesNotPublishTheOperatorNote covers the route the editor reads:
// the note is for agents, and the two texts they read carry it. The variable is
// set for real and the whole answer is compared, so the note would be caught
// under any field.
func TestInstanceDoesNotPublishTheOperatorNote(t *testing.T) {
	t.Setenv(operatorNoteEnv, testOperatorNote)
	note := operatorNoteFromEnv()
	if note == "" {
		t.Fatal("the note was refused, there is nothing to look for")
	}

	for _, tc := range []struct {
		name string
		demo demoSettings
		want string
	}{
		{"on a normal instance", demoSettings{}, `{"demoMode":false,"name":"toto","pagesUrl":""}`},
		{"on a showcase", demoOn, `{"demoMode":true,"email":"demo@faasbox.net","name":"toto","pagesUrl":"","password":"demo"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := tests.ApiScenario{
				Name:                  "the instance route " + tc.name + " with a note",
				Method:                http.MethodGet,
				URL:                   "/api/faasbox/instance",
				ExpectedStatus:        200,
				ExpectedContent:       []string{tc.want},
				NotExpectedContent:    []string{testOperatorNote, "operator"},
				ExpectedEvents:        map[string]int{"*": 0},
				TestAppFactory:        func(t testing.TB) *tests.TestApp { return demoApp(t) },
				DisableTestAppCleanup: true,
				BeforeTestFunc: func(t testing.TB, app *tests.TestApp, e *core.ServeEvent) {
					e.Router.GET("/api/faasbox/instance", instanceHandler(tc.demo, "toto", noPages))
					registerFaaSRoutesFor(app, e, t.TempDir(), apiKeysOnly, "toto", note, noPages)
				},
			}
			s.Test(t)
		})
	}
}

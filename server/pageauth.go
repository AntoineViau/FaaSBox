package main

import (
	"crypto/subtle"
	"errors"
	"sync"
	"time"

	"github.com/pocketbase/pocketbase/core"
	"golang.org/x/crypto/bcrypt"
)

// What a visitor of a protected page has to show, for the function and for the
// files of its public/ alike. admitVisitor (pagehandler.go) reads the Authorization
// header and answers; the deciding is here, callable without a request, on the
// cut manage.go and manageops.go follow.
//
// Two decisions of the user frame it, and are not oversights: there is no
// limiter and no lockout against brute force, and no guard against a page
// served over http:// — Basic Auth sends the password with every request, and
// serving the pages over TLS is the host's job. What is held here is that a
// refusal tells the visitor nothing: not whether the name exists, not what
// failed, not even by how long the answer took.

// errPageAuthRequired refuses a visitor of a protected page. One refusal for
// every case — no credentials, malformed ones, an unknown name, a wrong
// password — and the 401 that carries it is fixed.
var errPageAuthRequired = errors.New("authentication required")

// dummyPasswordHash is what a password is compared against when the name
// matches no account. Without it an unknown name would answer at once and a
// known one after a bcrypt comparison, and the duration of the 401 would say
// which names exist. Computed once, on the first protected page asked for.
//
// A failure leaves it nil, and the comparison then fails at once: the visitor is
// still refused, and the only loss is the uniform duration.
var dummyPasswordHash = sync.OnceValue(func() []byte {
	hash, _ := bcrypt.GenerateFromPassword([]byte("faasbox: no account has this name"), bcrypt.DefaultCost)
	return hash
})

// comparePassword is bcrypt's comparison. It is a variable so that a test can
// count what a request costs: a verification remembered by pageauthcache.go is
// one that does not come through here.
var comparePassword = bcrypt.CompareHashAndPassword

// authenticatePageVisitor decides whether a visitor may open the page of a
// function, given what r.BasicAuth() read off the request.
//
// A function that carries no account has an open page: the answer is an empty
// name and no error, and the page behaves as it always did. Otherwise the
// answer is the name the visitor signed in with, or errPageAuthRequired. Any
// other error is ours — the accounts could not be read — and the caller fails
// closed.
//
// Every name is compared, in constant time, and the loop does not stop at the
// first match. A name that decrypts to nothing — a value written under another
// key — matches nobody. The password is then compared against the hash of the
// matching account, or against dummyPasswordHash when there is none, so both
// refusals cost one bcrypt comparison. A password past bcrypt's limit can match
// no stored one, which never exceeds it, and it is refused after the same
// comparison.
//
// A comparison that succeeded is remembered for a few minutes
// (pageauthcache.go); one that failed never is, so every refusal pays bcrypt.
// The key is computed for an unknown name too, over the dummy hash: its cost
// grows with the password sent, and skipping it would tell a known name from an
// unknown one to whoever sends a very long one.
func authenticatePageVisitor(app core.App, functionId, user, pass string, ok bool) (string, error) {
	records, err := functionPageAccounts(app, functionId)
	if err != nil {
		return "", err
	}
	if len(records) == 0 {
		return "", nil
	}
	if !ok || user == "" {
		return "", errPageAuthRequired
	}

	var match *core.Record
	for _, record := range records {
		name := pageAccountUsername(app, record)
		if name != "" && subtle.ConstantTimeCompare([]byte(name), []byte(user)) == 1 {
			match = record
		}
	}

	accountId, hash := "", dummyPasswordHash()
	if match != nil {
		accountId, hash = match.Id, []byte(match.GetString("passwordHash"))
	}
	login := verifiedPageLogins.key(accountId, string(hash), pass)
	if match != nil && verifiedPageLogins.holds(login, time.Now()) {
		return user, nil
	}
	compared := comparePassword(hash, []byte(pass))
	if match == nil || compared != nil || len(pass) > maxPasswordBytes {
		return "", errPageAuthRequired
	}
	verifiedPageLogins.remember(login, time.Now())
	return user, nil
}

package connections

import "errors"

// What a failed call says about the account.
//
// An account's status changes only for a failure of the account itself: a
// sign-in the service no longer takes (errAuth), a scope it never granted
// (accountFault), or an MCP service that would not set up a session. Every
// other failure is that one call's answer and is reported on that call only:
// the service saying a thread, channel or page does not exist, an argument it
// cannot use, a result Mewla cannot read, a rate limit, a 5xx or no answer at
// all. Marking the account for those once left a working Slack account in
// "error" for twelve hours, because "that thread does not exist" looked like
// a lost sign-in to whatever read the status next.

// requestError is a service's answer about one request: the thing asked for is
// not there, the arguments were refused. It is not about the account.
type requestError struct{ msg string }

func (e requestError) Error() string { return e.msg }

// accountFault is a service's answer that the account cannot do what it
// connected to do, though its sign-in still holds (a scope it was never
// granted). Only the person fixes it, so the account shows it.
type accountFault struct{ msg string }

func (e accountFault) Error() string { return e.msg }

// statusAfterFailure is the status a failed call puts on its account, and
// whether it changes it at all.
func statusAfterFailure(err error) (status string, mark bool) {
	var fault accountFault
	var setup setupError
	switch {
	case err == nil:
		return "", false
	case isTransportError(err, errAuth):
		return "authorization_required", true
	case errors.As(err, &fault):
		return "error", true
	case transientFailure(err):
		return "", false
	case errors.As(err, &setup):
		// The service would not take a session at all (an endpoint that no
		// longer serves MCP): no call can work until the account is looked at.
		return "error", true
	}
	return "", false
}

// recordFailure puts a failed call's effect on the account's status. The
// reason shown for an account in "error" is the failure's own words.
func recordFailure(r *record, err error) {
	if status, mark := statusAfterFailure(err); mark {
		r.Account.Status = status
		r.Account.StatusReason = cutText(err.Error(), 300)
	}
}

// recordSuccess is the proof the account works: any failure it was marked
// with is over.
func recordSuccess(r *record) {
	r.Account.Status = "connected"
	r.Account.StatusReason = ""
}

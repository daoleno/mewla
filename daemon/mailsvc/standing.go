package mailsvc

import "strings"

// StandingNames are the addresses every mail domain is expected to take mail
// for (RFC 5321 section 4.5.1 for postmaster; abuse is where a site's operator
// writes about a sign-up). They are not mailboxes: they belong to the operator's
// Mewla account, never expire, and their mail goes to whichever computer of
// that account fetches first.
var StandingNames = []string{"postmaster", "abuse"}

// reservedNames can never be handed out as a mailbox. The standing names are
// among them; the rest are the usual role addresses, refused as "no such
// mailbox" unless named in StandingNames.
var reservedNames = []string{
	"postmaster", "abuse", "hostmaster", "webmaster", "admin", "administrator", "root",
	"security", "noreply", "no-reply", "mailer-daemon",
}

// Reserved reports whether local (the part before the @) is a name no
// mailbox may take.
func Reserved(local string) bool {
	local = strings.ToLower(local)
	for _, name := range reservedNames {
		if local == name {
			return true
		}
	}
	return false
}

// StandingAddress reports whether address (as a mailbox address on domain) is
// one of the standing addresses.
func StandingAddress(address, domain string) bool {
	local, host, ok := strings.Cut(strings.ToLower(address), "@")
	if !ok || host != strings.ToLower(domain) {
		return false
	}
	return isStandingLocal(local)
}

func isStandingLocal(local string) bool {
	for _, name := range StandingNames {
		if local == name {
			return true
		}
	}
	return false
}

func standingAddresses(domain string) []string {
	out := make([]string, 0, len(StandingNames))
	for _, name := range StandingNames {
		out = append(out, name+"@"+domain)
	}
	return out
}

// StandingLocal reports whether address names a standing address on any
// domain: the computer that receives one adopts it as a mailbox of its own.
func StandingLocal(address string) bool {
	local, _, ok := strings.Cut(strings.ToLower(address), "@")
	return ok && isStandingLocal(local)
}

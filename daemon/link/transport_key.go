package link

import (
	"encoding/hex"
	"fmt"
	"strings"
)

// TransportKeyVersion is the version of the transport key a daemon tells a
// paired app (the server's `transport_key` message).
const TransportKeyVersion = 1

// TransportKeyBindingPayload is what the daemon key signs to tell a paired app
// the SHA-256 of this computer's transport key: an app paired at a plain
// address takes the key, and from then on reaches that address only through TLS
// pinned to it, on this signature alone, never on the plain connection it came
// over (client/core/link/addressPin.ts transportKeyBinding, line for line).
// Every field is hex, so none can hold a newline.
func TransportKeyBindingPayload(daemonID, daemonPublicKey, transportPin string, issuedAtMS int64) ([]byte, error) {
	fields := []string{daemonID, daemonPublicKey, transportPin}
	for index, field := range fields {
		fields[index] = strings.ToLower(field)
		if decoded, err := hex.DecodeString(field); err != nil || len(decoded) != 32 {
			return nil, fmt.Errorf("transport key field %d is not 32-byte hex", index)
		}
	}
	return []byte(strings.Join([]string{
		fmt.Sprintf("%d", TransportKeyVersion), fields[0], fields[1], fields[2], fmt.Sprintf("%d", issuedAtMS),
	}, "\n")), nil
}

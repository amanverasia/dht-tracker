package api

import "net/http"

// securityTxtExpires is when the security.txt below must be reviewed and
// re-dated (RFC 9116 asks for less than a year ahead). TestSecurityTxt fails
// once it has passed, as a reminder.
const securityTxtExpires = "2027-11-25T00:00:00Z"

// securityTxt tells researchers how to report a vulnerability (RFC 9116).
const securityTxt = "Contact: mailto:support@amanverasia.com\n" +
	"Expires: " + securityTxtExpires + "\n" +
	"Preferred-Languages: en\n" +
	"Canonical: https://dht-tracker.esdy.cc/.well-known/security.txt\n"

func handleSecurityTxt(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Write([]byte(securityTxt))
}

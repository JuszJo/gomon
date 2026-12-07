package validation

import (
	"net/mail"
	"strings"
)

func IsValidEmail(email string) bool {
	trimmed := strings.TrimSpace(email)
	if trimmed == "" || len(trimmed) > 254 {
		return false
	}

	addr, err := mail.ParseAddress(trimmed)
	if err != nil {
		// mail.ParseAddress allows "Display Name <a@b.com>"; require exact match
		return false
	}
	if addr.Address != trimmed {
		return false
	}

	at := strings.LastIndex(addr.Address, "@")
	if at <= 0 || at == len(addr.Address)-1 {
		return false
	}

	domain := addr.Address[at+1:]
	if !strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") {
		return false
	}

	return true
}

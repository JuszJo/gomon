package middleware

import (
	"log"
	"net"
	"net/http"
)

func IPMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			ip = r.RemoteAddr
		}

		log.Printf("request from IP: %s", ip)
		next.ServeHTTP(w, r)
	})
}

func LogIP(fn http.HandlerFunc) http.Handler {
	return IPMiddleware(fn)
}

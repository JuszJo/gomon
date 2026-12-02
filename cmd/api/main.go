package main

import (
	"fmt"
	"log"
	"net/http"
)

func homeHandler(w http.ResponseWriter, r *http.Request) {
	fmt.Fprintln(w, "Hello from Go!")
}

func helloHandler(w http.ResponseWriter, r *http.Request) {
	fmt.Fprintf(w, "Hi there, %s!", r.URL.Path[len("/hello/"):])
}

func main() {
	// Register route handlers
	http.HandleFunc("/", homeHandler)
	http.HandleFunc("/hello/", helloHandler)

	fmt.Println("Server running at http://localhost:8080")

	// Start the server and log any errors
	log.Fatal(http.ListenAndServe(":8080", nil))
}

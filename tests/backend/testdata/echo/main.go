// A private TCP origin for measuring payload bytes over an existing proxy stream.
package main

import (
	"io"
	"log"
	"net"
	"net/http"
	"os"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "tls-target" {
		// The REALITY handshake connects to this private HTTP/2 target.
		log.Fatal(http.ListenAndServeTLS("127.0.0.1:18443", "/tmp/matrix.crt", "/tmp/matrix.key", http.NotFoundHandler()))
	}
	l, err := net.Listen("tcp4", "127.0.0.1:18080")
	if err != nil {
		log.Fatal(err)
	}
	for {
		c, err := l.Accept()
		if err != nil {
			log.Fatal(err)
		}
		go func() { defer c.Close(); _, _ = io.Copy(c, c) }()
	}
}

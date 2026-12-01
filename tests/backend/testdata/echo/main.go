// A private TCP origin for measuring payload bytes over an existing proxy stream.
package main

import (
	"io"
	"log"
	"net"
)

func main() {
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

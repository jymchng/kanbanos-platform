package main

// go run ./scripts/genhash <secret> [<secret>...] prints PBKDF2 hashes
// compatible with internal/shared/hash. Used to generate seed credentials.

import (
	"fmt"
	"os"

	"github.com/kanbanos/platform/internal/shared/hash"
)

func main() {
	for _, s := range os.Args[1:] {
		h, err := hash.HashSecret(s)
		if err != nil {
			panic(err)
		}
		fmt.Printf("%s => %s\n", s, h)
	}
}

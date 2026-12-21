// mktoken mints a platform JWT for local testing (never for production).
package main

import (
	"fmt"
	"os"
	"time"

	"github.com/kanbanos/platform/internal/shared/authx"
)

func main() {
	secret := os.Args[1]
	sub := os.Args[2]
	tenant := os.Args[3]
	typ := os.Args[4]
	cred := os.Args[5]
	token, err := authx.IssueToken([]byte(secret), map[string]any{
		authx.ClaimSub: sub, authx.ClaimTenant: tenant, authx.ClaimType: typ, authx.ClaimCred: cred,
	}, 24*time.Hour)
	if err != nil {
		panic(err)
	}
	fmt.Println(token)
}

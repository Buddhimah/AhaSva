package main

import (
	"ahasva/internal/auth"
	"ahasva/internal/backup"
	"ahasva/internal/vault"
	"context"
	"encoding/json"
	"fmt"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/google/uuid"
	_ "golang.org/x/crypto/x509roots/fallback"
	"os"
	"time"
)

func main() {
	mode, run := os.Getenv("MODE"), os.Getenv("RUN_ID")
	if mode == "" {
		mode = "backup"
	}
	if run == "" {
		run = uuid.NewString()
	}
	var c auth.Credentials
	client := os.Getenv("AZURE_CLIENT_ID")
	if uuid.Validate(client) != nil || uuid.Validate(run) != nil || mode != "backup" && mode != "verify" && mode != "full" || json.Unmarshal([]byte(os.Getenv("GOOGLE_AUTH")), &c) != nil || c.Subject == "" || c.Subject != os.Getenv("SUBJECT") {
		fmt.Println("invalid worker configuration")
		os.Exit(2)
	}
	os.Unsetenv("GOOGLE_AUTH")
	cred, err := azidentity.NewManagedIdentityCredential(&azidentity.ManagedIdentityCredentialOptions{ID: azidentity.ClientID(client)})
	if err != nil {
		fmt.Println("managed identity unavailable")
		os.Exit(3)
	}
	v, err := vault.New(os.Getenv("ACCOUNT"), c.Subject, cred)
	if err != nil {
		fmt.Println(err)
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 24*time.Hour)
	defer cancel()
	fmt.Println("starting", mode, run)
	r, err := v.Execute(ctx, mode, run, func(ctx context.Context) (backup.Source, error) { d, _, e := auth.Connect(ctx, c); return d, e })
	if err != nil {
		fmt.Println(err)
		os.Exit(5)
	}
	fmt.Println(r.Summary())
	if r.Status != "complete" {
		os.Exit(4)
	}
}

package main

import (
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/clwsgruk/snapforge/internal/github"
	"github.com/clwsgruk/snapforge/internal/scan"
	"github.com/spf13/cobra"
)

type workerGitHub interface {
	scan.Gateway
	scan.InventoryReader
}

type workerDependencies struct {
	newGitHub func(github.Options) (workerGitHub, error)
	now       func() time.Time
	transport http.RoundTripper
}

func defaultWorkerDependencies() workerDependencies {
	return workerDependencies{
		newGitHub: func(options github.Options) (workerGitHub, error) {
			return github.NewWithToken(options)
		},
		now: time.Now,
	}
}

func (d workerDependencies) withTransport(transport http.RoundTripper) workerDependencies {
	d.transport = transport

	return d
}

func (d workerDependencies) client() (workerGitHub, error) {
	return d.clientWithToken(os.Getenv("GITHUB_TOKEN"))
}

func (d workerDependencies) clientWithToken(token string) (workerGitHub, error) {
	client, err := d.newGitHub(github.Options{AuthToken: token, Transport: d.transport})
	if err != nil {
		return nil, fmt.Errorf("initialise GitHub client: %w", err)
	}

	return client, nil
}

func requireFlags(command *cobra.Command, names ...string) {
	for _, name := range names {
		if err := command.MarkFlagRequired(name); err != nil {
			panic(err) // The flag was declared immediately above; absence is a programmer error.
		}
	}
}

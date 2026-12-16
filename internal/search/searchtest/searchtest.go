// Package searchtest starts Meilisearch in a container for tests. It is
// imported only from tests under the integration build tag.
package searchtest

import (
	"context"
	"fmt"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

// Image is the Meilisearch the tests run: the one dev/compose.yaml runs
// and the chart's bundled mode deploys. TestOnePin holds the three to
// one version.
//
// renovate: datasource=docker depName=getmeili/meilisearch
const Image = "getmeili/meilisearch:v1.60.1"

// MasterKey is the test server's master key.
const MasterKey = "lore-test-master-key-0123456789"

const startTimeout = 2 * time.Minute

// Server is a running Meilisearch container.
type Server struct {
	container testcontainers.Container
	// URL is where it answers.
	URL string
}

// Start runs Meilisearch on a free host port. The caller stops it with
// Stop.
func Start(ctx context.Context) (*Server, error) {
	c, err := testcontainers.Run(ctx, Image,
		testcontainers.WithExposedPorts("7700/tcp"),
		testcontainers.WithEnv(map[string]string{
			"MEILI_MASTER_KEY": MasterKey, "MEILI_NO_ANALYTICS": "true", "MEILI_ENV": "development",
		}),
		testcontainers.WithWaitStrategy(wait.ForHTTP("/health").WithPort("7700/tcp").WithStartupTimeout(startTimeout)),
	)
	if err != nil {
		return nil, fmt.Errorf("searchtest: start %s: %w", Image, err)
	}
	endpoint, err := c.PortEndpoint(ctx, "7700/tcp", "http")
	if err != nil {
		if stop := c.Terminate(context.WithoutCancel(ctx)); stop != nil {
			err = fmt.Errorf("%w (and stopping it: %w)", err, stop)
		}
		return nil, fmt.Errorf("searchtest: address of %s: %w", Image, err)
	}
	return &Server{container: c, URL: endpoint}, nil
}

// Stop removes the container.
func (s *Server) Stop(ctx context.Context) error {
	if err := s.container.Terminate(ctx); err != nil {
		return fmt.Errorf("searchtest: stop: %w", err)
	}
	return nil
}

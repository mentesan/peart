// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"bytes"
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestPortalBinaryNeverLinksInternalHTTPAPI is CLAUDE.md's and ADR 0007's own "portal nunca importa
// httpapi" invariant, made into a test that breaks the build if violated instead of merely being
// true because nobody has added the import yet -- task C-04, the last item docs/security-
// verification.md's own "lacunas conhecidas" listed, the same "a rota sem declaração impede a
// inicialização" spirit TestRouterBuildFailsOnRouteWithoutAuthorization already gives negação por
// padrão.
//
// It asks the toolchain for cmd/peart-portal's own transitive dependency closure, not merely this
// package's own direct imports: that is the guarantee docs/security.md section 3.1 actually needs
// ("comprometer o peart-portal não pode dar acesso... à escrita no banco"), because
// internal/httpapi could reach the portal binary through some future indirect path -- a shared
// helper package that itself imports it, for instance -- without internal/portal ever importing it
// directly, and only go list -deps, not a grep of this package's own import block, catches that
// too.
func TestPortalBinaryNeverLinksInternalHTTPAPI(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "go", "list", "-deps", "github.com/mentesan/peart/cmd/peart-portal")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list -deps github.com/mentesan/peart/cmd/peart-portal: %v\n%s", err, stderr.String())
	}

	const forbidden = "github.com/mentesan/peart/internal/httpapi"
	for _, dep := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if dep == forbidden {
			t.Fatalf(
				"cmd/peart-portal transitively depends on %s, want it never to: ADR 0007's own trust boundary "+
					"requires the portal binary to never link the internal surface's handlers",
				forbidden,
			)
		}
	}
}

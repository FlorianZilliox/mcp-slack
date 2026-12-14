//go:build realslack

package provider

// Preuve sur le vrai Slack de la reconnexion en cours de route. Ne tourne
// qu'à la demande, avec une session rangée par « mcp-slack login » :
//
//	go test -tags realslack ./pkg/provider/ -run TestRealReauth -v
//
// Par défaut, le rafraîchissement relit la session rangée (pas de fenêtre).
// Avec MCP_SLACK_REAL_REFRESH=1 et MCP_SLACK_BIN=<chemin du binaire>, il lance
// le vrai « mcp-slack refresh » (fenêtre Chrome ~15 s). Aucun jeton n'est affiché.

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/florianzilliox/mcp-slack/pkg/transport"
	"github.com/slack-go/slack"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

type sessionRangee struct {
	Workspace string `json:"workspace"`
	XOXC      string `json:"xoxc"`
	XOXD      string `json:"xoxd"`
	XOXDS     string `json:"xoxd_s"`
	DBD       string `json:"dbd"`
}

func chargerSession(t *testing.T) sessionRangee {
	dir, err := os.UserConfigDir()
	require.NoError(t, err)
	b, err := os.ReadFile(filepath.Join(dir, "mcp-slack", "auth.json"))
	if err != nil {
		t.Skip("pas de session rangée (mcp-slack login) : test sauté")
	}
	var s sessionRangee
	require.NoError(t, json.Unmarshal(b, &s))
	require.NotEmpty(t, s.XOXC)
	return s
}

func poserEnv(s sessionRangee) {
	os.Setenv("SLACK_MCP_XOXC_TOKEN", s.XOXC)
	os.Setenv("SLACK_MCP_XOXD_TOKEN", s.XOXD)
	os.Setenv("SLACK_MCP_XOXD_S", s.XOXDS)
	os.Setenv("SLACK_MCP_DBD", s.DBD)
}

func TestRealReauth(t *testing.T) {
	s := chargerSession(t)
	logger := zap.NewNop()
	ctx := context.Background()

	// Client volontairement cassé : même session, cookie « dbd » abîmé.
	casse := s
	casse.DBD = s.DBD + "x"
	poserEnv(casse)
	authCasse, err := buildXOXCAuth(casse.XOXC, casse.XOXD)
	require.NoError(t, err)
	clientCasse := &MCPSlackClient{
		slackClient:  slack.New(authCasse.SlackToken(), slack.OptionHTTPClient(transport.ProvideHTTPClient(authCasse.Cookies(), logger))),
		authProvider: authCasse,
	}
	ap := &ApiProvider{client: clientCasse, logger: logger}

	debut := time.Now()
	_, err = ap.api().AuthTestContext(ctx)
	require.Error(t, err, "Slack aurait dû refuser le cookie abîmé")
	require.True(t, IsAuthError(err), "refus non reconnu comme une session expirée : %v", err)
	t.Logf("1) appel avec la session abîmée : refusé (%v)", err)

	orig := AuthRefreshFunc
	t.Cleanup(func() { AuthRefreshFunc = orig })
	fenetres := 0
	AuthRefreshFunc = func() error {
		if os.Getenv("MCP_SLACK_REAL_REFRESH") == "1" {
			fenetres++
			cmd := exec.Command(os.Getenv("MCP_SLACK_BIN"), "refresh", s.Workspace)
			cmd.Stderr = os.Stderr
			if err := cmd.Run(); err != nil {
				return err
			}
		}
		poserEnv(chargerSession(t))
		return nil
	}

	require.NoError(t, ap.Reauthenticate(debut))
	t.Logf("2) reconnexion : client remplacé (fenêtres Chrome ouvertes : %d)", fenetres)

	resp, err := ap.api().AuthTestContext(ctx)
	require.NoError(t, err, "l'appel rejoué aurait dû passer")
	require.NotEmpty(t, resp.TeamID)
	t.Logf("3) appel rejoué : accepté (équipe %s, utilisateur %s)", resp.Team, resp.User)

	// Un second refus lancé avant la reconnexion ne doit pas rouvrir de fenêtre.
	require.NoError(t, ap.Reauthenticate(debut))
	t.Logf("4) second refus antérieur à la reconnexion : rien à refaire (fenêtres : %d)", fenetres)
}

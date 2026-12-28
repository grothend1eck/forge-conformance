//go:build acceptance

package forge_test

import (
	"encoding/base64"
	"os"
	"testing"

	"github.com/updatecli/updatecli/acceptance"
)

func TestForge(t *testing.T) {
	suite := acceptance.Suite{
		"gitea@gitea":   giteaInstance("gitea", giteaImage),
		"gitea@forgejo": giteaInstance("forgejo", forgejoImage),
		"gitlab":        gitLabInstance(),
		"github":        githubInstance(),
	}
	target := os.Getenv("UPDATECLI_ACCEPTANCE")
	for name, impl := range suite {
		switch target {
		case "", "local":
			impl.Deferred = name == "github" || name == "gitlab"
		case "containers":
			impl.Deferred = name == "github"
		case "gitlab", "github":
			impl.Deferred = name != target
		default:
			t.Fatalf("unknown acceptance environment %q", target)
		}
		suite[name] = impl
	}
	suite.Run(t)
}

type project struct {
	kind, url, owner, name, branch string
	user, token                    string
}

func (p project) baseBranch() string { return p.branch }

func (p project) cli() acceptance.CLI {
	cli := acceptance.CLI{
		Env: []string{
			"FORGE=" + p.kind, "FORGE_URL=" + p.url, "OWNER=" + p.owner, "REPOSITORY=" + p.name,
			"BRANCH=" + p.branch, "FORGE_USER=" + p.user, "FORGE_TOKEN=" + p.token,
		},
		Secrets: []string{p.token, base64.StdEncoding.EncodeToString([]byte(p.user + ":" + p.token))},
	}
	if p.kind == "github" {
		cli.Env = append(cli.Env, "NO_PROXY=github.com,api.github.com")
	}
	return cli
}

func versionFile(version string) string {
	return "version: " + version + "\nkeep: untouched\n"
}

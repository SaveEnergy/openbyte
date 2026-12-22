package deploy_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDeployUsesOneVerifiedSSHConnection(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("deployment scripts target POSIX servers")
	}

	t.Run("host defaults", func(t *testing.T) { checkVerifiedDeploy(t, "") })
	t.Run("Actions admin digest", func(t *testing.T) { checkVerifiedDeploy(t, strings.Repeat("abc01234", 8)) })
}

func checkVerifiedDeploy(t *testing.T, digest string) {
	stateDir := t.TempDir()
	binDir := filepath.Join(stateDir, "bin")
	remoteDir := filepath.Join(stateDir, "remote")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("create fake bin directory: %v", err)
	}
	if err := os.MkdirAll(remoteDir, 0o755); err != nil {
		t.Fatalf("create remote directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(remoteDir, ".env"), nil, 0o600); err != nil {
		t.Fatalf("write deployment env: %v", err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "deployment"), []byte("missing\n"), 0o600); err != nil {
		t.Fatalf("seed deployment state: %v", err)
	}

	writeExecutable(t, filepath.Join(binDir, "docker"), fakeDocker)
	writeExecutable(t, filepath.Join(binDir, "timeout"), "#!/bin/sh\nshift\nexec \"$@\"\n")
	writeExecutable(t, filepath.Join(binDir, "ssh-keyscan"), "#!/bin/sh\necho scanned-key\n")
	writeExecutable(t, filepath.Join(binDir, "ssh-keygen"), "#!/bin/sh\necho '256 SHA256:test host (ED25519)'\n")
	writeExecutable(t, filepath.Join(binDir, "ssh"), fakeSSH)

	root := repositoryRoot(t)
	cmd := exec.Command("bash", filepath.Join(root, "scripts", "deploy", "deploy.sh"))
	cmd.Dir = root
	cmd.Env = append(os.Environ(),
		"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"FAKE_STATE_DIR="+stateDir,
		"FAKE_SCENARIO=success",
		"SSH_HOST=host.example",
		"SSH_HOST_FINGERPRINT=SHA256:test",
		"SSH_USER=deploy",
		"REMOTE_DIR="+remoteDir,
		"SSH_KEY=test-key",
		"GHCR_USERNAME=test-user",
		"GHCR_TOKEN=test-token",
		"THEME_ADMIN_TOKEN_SHA256="+digest,
		"DEPLOY_TAG=new",
		"GITHUB_REPOSITORY_OWNER=SaveEnergy",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("deploy failed: %v\n%s", err, output)
	}
	if strings.Contains(string(output), "test-token") || (digest != "" && strings.Contains(string(output), digest)) {
		t.Fatal("deployment logged credentials")
	}
	// Compose must see the digest only if one was supplied. An empty
	// environment variable would mask a value in the host's .env file.
	got, err := os.ReadFile(filepath.Join(stateDir, "compose-digest"))
	want := digest
	if want == "" {
		want = "unset"
	}
	if err != nil || string(got) != want {
		t.Fatalf("unexpected Compose admin digest, read error %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(remoteDir, ".env")); err != nil || len(data) != 0 {
		t.Fatal("deployment changed the host environment file")
	}
	for _, invalid := range []string{"short", strings.Repeat("z", 64), strings.Repeat("a", 64) + "\nextra"} {
		bad := exec.Command(cmd.Path, cmd.Args[1:]...)
		bad.Dir = cmd.Dir
		bad.Env = append(cmd.Env, "THEME_ADMIN_TOKEN_SHA256="+invalid)
		if output, err := bad.CombinedOutput(); err == nil || !strings.Contains(string(output), "64-character hexadecimal digest") || strings.Contains(string(output), invalid) {
			t.Fatal("expected invalid admin digest to be rejected privately before SSH")
		}
	}

	// All keys supplied to SSH must be pinned, including additional scan results.
	writeExecutable(t, filepath.Join(binDir, "ssh-keygen"), "#!/bin/sh\necho '256 SHA256:test host (ED25519)'\necho '256 SHA256:other host (ED25519)'\n")
	untrusted := exec.Command(cmd.Path, cmd.Args[1:]...)
	untrusted.Dir, untrusted.Env = cmd.Dir, cmd.Env
	if output, err := untrusted.CombinedOutput(); err == nil || !strings.Contains(string(output), "ssh host fingerprint mismatch") {
		t.Fatalf("expected rejection of additional host key: %v\n%s", err, output)
	}

	count, err := os.ReadFile(filepath.Join(stateDir, "ssh-count"))
	if err != nil {
		t.Fatalf("read SSH count: %v", err)
	}
	if got := strings.TrimSpace(string(count)); got != "1" {
		t.Fatalf("SSH connection count = %q, want 1", got)
	}
	for _, path := range []string{
		"docker/docker-compose.yaml",
		"docker/docker-compose.traefik.yaml",
		"docker/traefik-openbyte.yaml",
		"scripts/deploy/deploy_host.sh",
	} {
		if _, err := os.Stat(filepath.Join(remoteDir, path)); err != nil {
			t.Fatalf("synced file %s: %v", path, err)
		}
	}
	if _, err := os.Stat(filepath.Join(remoteDir, ".openbyte-deploy-checksums")); !os.IsNotExist(err) {
		t.Fatalf("checksum manifest was not removed: %v", err)
	}
}

func TestHostDeployRollback(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("POSIX sh is required")
	}
	if runtime.GOOS == "windows" {
		t.Skip("deployment host script targets POSIX servers")
	}

	tests := []struct {
		name            string
		scenario        string
		wantSuccess     bool
		wantDeployment  string
		wantRollback    bool
		wantDeploy      bool
		wantDiagnostics bool
	}{
		{name: "success", scenario: "success", wantSuccess: true, wantDeployment: "new", wantDeploy: true},
		{name: "first deployment", scenario: "no_previous", wantSuccess: true, wantDeployment: "new", wantDeploy: true},
		{name: "unsupported Compose", scenario: "old_compose", wantDeployment: "old"},
		{name: "ignored port reset", scenario: "old_port_merge", wantDeployment: "old"},
		{name: "missing Traefik subnet", scenario: "missing_proxy_subnet", wantDeployment: "old"},
		{name: "image mismatch", scenario: "image_mismatch", wantDeployment: "old", wantRollback: true, wantDeploy: true},
		{name: "unhealthy openbyte", scenario: "app_unhealthy", wantDeployment: "old", wantRollback: true, wantDeploy: true, wantDiagnostics: true},
		{
			name:            "unhealthy traefik restores previous app",
			scenario:        "traefik_unhealthy",
			wantDeployment:  "old",
			wantRollback:    true,
			wantDeploy:      true,
			wantDiagnostics: true,
		},
		{name: "compose failure", scenario: "compose_failure", wantDeployment: "old", wantRollback: true, wantDeploy: true, wantDiagnostics: true},
		{name: "rollback wait failure", scenario: "rollback_wait_failure", wantDeployment: "new", wantRollback: true, wantDeploy: true, wantDiagnostics: true},
		{name: "rollback image mismatch", scenario: "rollback_image_mismatch", wantDeployment: "old", wantRollback: true, wantDeploy: true, wantDiagnostics: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stateDir := t.TempDir()
			binDir := filepath.Join(stateDir, "bin")
			if err := os.Mkdir(binDir, 0o755); err != nil {
				t.Fatalf("create fake bin directory: %v", err)
			}
			initialDeployment := "old\n"
			if tt.scenario == "no_previous" {
				initialDeployment = "missing\n"
			}
			if err := os.WriteFile(filepath.Join(stateDir, "deployment"), []byte(initialDeployment), 0o600); err != nil {
				t.Fatalf("seed deployment state: %v", err)
			}
			writeExecutable(t, filepath.Join(binDir, "docker"), fakeDocker)
			envContents := "TRUST_PROXY_HEADERS=false\nTRUSTED_PROXY_CIDRS=\"10.0.0.0/8,192.168.0.0/16\"\n"
			if err := os.WriteFile(filepath.Join(stateDir, ".env"), []byte(envContents), 0o600); err != nil {
				t.Fatalf("write deployment env: %v", err)
			}

			cmd := exec.Command("sh", filepath.Join(repositoryRoot(t), "scripts", "deploy", "deploy_host.sh"))
			cmd.Stdin = strings.NewReader("test-token\n")
			cmd.Env = append(os.Environ(),
				"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
				"FAKE_STATE_DIR="+stateDir,
				"FAKE_SCENARIO="+tt.scenario,
				"REMOTE_DIR="+stateDir,
				"GHCR_USERNAME=test-user",
				"GHCR_TOKEN=",
				"OWNER_LC=saveenergy",
				"DEPLOY_TAG=new",
				"SERVER_NAME=",
			)
			output, err := cmd.CombinedOutput()
			if tt.wantSuccess && err != nil {
				t.Fatalf("deploy failed: %v\n%s", err, output)
			}
			if !tt.wantSuccess && err == nil {
				t.Fatalf("deploy succeeded unexpectedly:\n%s", output)
			}
			deployment, err := os.ReadFile(filepath.Join(stateDir, "deployment"))
			if err != nil {
				t.Fatalf("read deployment state: %v", err)
			}
			if got := strings.TrimSpace(string(deployment)); got != tt.wantDeployment {
				t.Fatalf("deployed image = %q, want %q\noutput:\n%s", got, tt.wantDeployment, output)
			}

			logContents, err := os.ReadFile(filepath.Join(stateDir, "docker.log"))
			if err != nil {
				t.Fatalf("read Docker log: %v", err)
			}
			logText := string(logContents)
			if strings.Contains(logText, "docker-compose.ghcr.yaml") {
				t.Fatalf("deployment still used the removed GHCR Compose file:\n%s", logText)
			}
			if !strings.Contains(logText, "compose up --help") {
				t.Fatalf("deployment did not check Compose wait support:\n%s", logText)
			}
			if tt.scenario == "old_compose" {
				if !strings.Contains(string(output), "Docker Compose with up --wait-timeout support is required") {
					t.Fatalf("unsupported Compose failure was unclear:\n%s", output)
				}
				commands := strings.Split(strings.TrimSpace(logText), "\n")
				if len(commands) != 1 || !strings.Contains(commands[0], "compose up --help") {
					t.Fatalf("unsupported Compose mutated deployment state:\n%s", logText)
				}
				return
			}
			if tt.scenario == "old_port_merge" {
				if !strings.Contains(string(output), "!reset") || strings.Contains(logText, " login ") ||
					strings.Contains(logText, " network ") || strings.Contains(logText, " pull ") {
					t.Fatalf("unsafe port mapping must stop deployment before login: %s\n%s", output, logText)
				}
				return
			}

			newDeploy := composeUpCommand(logText, "new")
			if got := newDeploy != ""; got != tt.wantDeploy {
				t.Fatalf("new deploy command present = %v, want %v\nlog:\n%s", got, tt.wantDeploy, logText)
			}
			if tt.wantDeploy {
				composeFiles := "-f docker/docker-compose.yaml -f docker/docker-compose.traefik.yaml"
				if !strings.Contains(newDeploy, composeFiles) {
					t.Fatalf("deployment did not use the base and Traefik Compose files:\n%s", logText)
				}
				wantCIDRs := "172.18.0.0/16,fd00:dead:beef::/64"
				if !strings.Contains(newDeploy, "TRUST_PROXY_HEADERS=true") {
					t.Fatalf("new deployment does not trust proxy headers:\n%s", logText)
				}
				if !strings.Contains(newDeploy, "TRUSTED_PROXY_CIDRS="+wantCIDRs) {
					t.Fatalf("new deployment trusted proxy CIDRs missing %q:\n%s", wantCIDRs, logText)
				}
				if strings.Contains(newDeploy, "10.0.0.0/8") || strings.Contains(newDeploy, "192.168.0.0/16") {
					t.Fatalf("new deployment retained stale proxy CIDRs:\n%s", logText)
				}
				if !strings.Contains(newDeploy, " up --wait --wait-timeout 60") {
					t.Fatalf("new deployment did not use the bounded Compose health gate:\n%s", newDeploy)
				}
				if strings.Contains(newDeploy, "--force-recreate") {
					t.Fatalf("new deployment force-recreated the full stack:\n%s", logText)
				}
			}

			rollbackDeploy := composeUpCommand(logText, "rollback-new")
			if got := rollbackDeploy != ""; got != tt.wantRollback {
				t.Fatalf("rollback command present = %v, want %v\nlog:\n%s", got, tt.wantRollback, logText)
			}
			if tt.wantRollback && !strings.Contains(rollbackDeploy, " up --wait --wait-timeout 60 --no-deps --force-recreate openbyte") {
				t.Fatalf("rollback did not use the bounded single-service health gate:\n%s", rollbackDeploy)
			}
			if tt.wantDiagnostics {
				for _, container := range []string{"openbyte", "traefik"} {
					if !strings.Contains(logText, "inspect "+container+" --format {{json .State}}") {
						t.Fatalf("missing %s state diagnostics:\n%s", container, logText)
					}
				}
			}
			if tt.scenario == "rollback_wait_failure" && !strings.Contains(string(output), "rollback compose up failed") {
				t.Fatalf("rollback wait failure was not reported:\n%s", output)
			}
			if tt.scenario == "rollback_image_mismatch" && !strings.Contains(string(output), "rollback image mismatch expected_id=old-id running_id=wrong-old-id") {
				t.Fatalf("rollback image mismatch was not reported:\n%s", output)
			}
		})
	}
}

func writeExecutable(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(contents), 0o700); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func composeUpCommand(logText, imageTag string) string {
	marker := "IMAGE_TAG=" + imageTag + " compose "
	for _, line := range strings.Split(logText, "\n") {
		if strings.Contains(line, marker) && strings.Contains(line, " up ") {
			return line
		}
	}
	return ""
}

const fakeDocker = `#!/bin/sh
set -eu
printf 'IMAGE_TAG=%s %s TRUST_PROXY_HEADERS=%s TRUSTED_PROXY_CIDRS=%s\n' \
  "${IMAGE_TAG:-}" "$*" "${TRUST_PROXY_HEADERS:-}" "${TRUSTED_PROXY_CIDRS:-}" >> "$FAKE_STATE_DIR/docker.log"

command=$1
shift
case "$command" in
  login)
    test "$*" = "ghcr.io -u test-user --password-stdin"
    test -z "${GHCR_TOKEN:-}"
    IFS= read -r registry_token
    test "$registry_token" = test-token
    exit 0
    ;;
  logout)
    exit 0
    ;;
  network)
    case "$*" in
      inspect*--format*)
        if [ "$FAKE_SCENARIO" != missing_proxy_subnet ]; then
          printf '172.18.0.0/16,fd00:dead:beef::/64,'
        fi
        ;;
    esac
    exit 0
    ;;
  image)
    subcommand=$1
    shift
    case "$subcommand" in
      inspect)
        echo new-id
        ;;
      rm|tag)
        exit 0
        ;;
      *)
        echo "unexpected docker image command: $subcommand" >&2
        exit 1
        ;;
    esac
    ;;
  compose)
    if [ "${1:-}" = up ] && [ "${2:-}" = --help ]; then
      echo 'Usage: docker compose up [OPTIONS]'
      echo '      --wait              Wait for services to be running or healthy'
      if [ "$FAKE_SCENARIO" != old_compose ]; then
        echo '      --wait-timeout int  Maximum duration in seconds to wait'
      fi
      exit 0
    fi
    printf '%s' "${THEME_ADMIN_TOKEN_SHA256-unset}" > "$FAKE_STATE_DIR/compose-digest"
    action=
    for argument in "$@"; do
      case "$argument" in
        config|pull|up) action=$argument ;;
      esac
    done
    case "$action" in
      config)
        echo 'services:'
        echo '  openbyte:'
        if [ "$FAKE_SCENARIO" = old_port_merge ]; then
          echo '    ports:'
          echo '      - published: "8080"'
        fi
        exit 0
        ;;
      pull)
        exit 0
        ;;
      up)
        case "${IMAGE_TAG:-}" in
          new)
            if [ "$FAKE_SCENARIO" = compose_failure ]; then
              exit 1
            fi
            echo new > "$FAKE_STATE_DIR/deployment"
            case "$FAKE_SCENARIO" in
              app_unhealthy|traefik_unhealthy|rollback_wait_failure|rollback_image_mismatch)
                exit 1
                ;;
            esac
            ;;
          rollback-*)
            : > "$FAKE_STATE_DIR/rollback-attempted"
            if [ "$FAKE_SCENARIO" = rollback_wait_failure ]; then
              exit 1
            fi
            echo old > "$FAKE_STATE_DIR/deployment"
            ;;
        esac
        exit 0
        ;;
      *)
        echo "unexpected docker compose command" >&2
        exit 1
        ;;
    esac
    ;;
  inspect)
    deployment=$(cat "$FAKE_STATE_DIR/deployment")
    case "$*" in
      *'{{.Image}}'*)
        if [ "$deployment" = missing ]; then
          exit 0
        elif [ "$deployment" = old ]; then
          if [ "$FAKE_SCENARIO" = rollback_image_mismatch ] && [ -f "$FAKE_STATE_DIR/rollback-attempted" ]; then
            echo wrong-old-id
          else
            echo old-id
          fi
        elif [ "$FAKE_SCENARIO" = image_mismatch ]; then
          echo wrong-id
        else
          echo new-id
        fi
        ;;
      *)
        echo '{}'
        ;;
    esac
    ;;
  *)
    echo "unexpected docker command: $command" >&2
    exit 1
    ;;
esac
`

const fakeSSH = `#!/bin/sh
set -eu
test -z "${GHCR_TOKEN:-}" && test -z "${SSH_KEY:-}" || exit 1
test -z "${THEME_ADMIN_TOKEN_SHA256:-}" || exit 1
case "$*" in *test-token*|*abc01234abc01234*) echo 'credentials in SSH arguments' >&2; exit 1 ;; esac
case "$*" in *StrictHostKeyChecking=yes*) ;; *) exit 1 ;; esac
case "$*" in *GlobalKnownHostsFile=/dev/null*) ;; *) exit 1 ;; esac
count_file="$FAKE_STATE_DIR/ssh-count"
count=0
test ! -f "$count_file" || count=$(cat "$count_file")
echo $((count + 1)) > "$count_file"
for argument in "$@"; do
  remote_command=$argument
done
exec sh -c "$remote_command"
`

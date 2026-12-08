package auth

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/roboalchemist/kvm-cli/pkg/jetkvm"
	"github.com/roboalchemist/kvm-cli/pkg/redact"
)

// ResolveJetKVM resolves the URL and password for a JetKVM Mini. The Mini has
// no username, so the username layer is skipped entirely (a configured
// username is ignored).
//
// The same priority chain applies: explicit values, KVM_* env, GLKVM_* env,
// gopass env/GLKVM_*, then ~/.config/kvm-cli/config.json, then an interactive
// prompt when stdin is a TTY.
func ResolveJetKVM(flagURL, flagPass string) (Credentials, error) {
	return resolveJetKVM(flagURL, flagPass, true)
}

// ResolveJetKVMPassive is ResolveJetKVM without interactive prompting. Device
// detection uses it so a GLKVM user is never prompted for a JetKVM password
// before the device family is known.
func ResolveJetKVMPassive(flagURL, flagPass string) (Credentials, error) {
	return resolveJetKVM(flagURL, flagPass, false)
}

func resolveJetKVM(flagURL, flagPass string, prompt bool) (Credentials, error) {
	cfg, err := LoadConfig()
	if err != nil {
		return Credentials{}, err
	}
	creds := Credentials{
		URL:      resolveField(flagURL, "KVM_URL", "GLKVM_URL", "GLKVM_URL", cfg.URL),
		Password: resolveField(flagPass, "KVM_PASSWORD", "GLKVM_PASSWORD", "GLKVM_PASSWORD", cfg.Password),
		Timeout:  resolveTimeout(cfg),
		Insecure: resolveInsecure(cfg),
	}
	if prompt && interactivePrompt() {
		reader := bufio.NewReader(os.Stdin)
		if creds.URL == "" {
			v, err := promptLine(reader, "JetKVM URL")
			if err != nil {
				return Credentials{}, err
			}
			creds.URL = v
		}
		if creds.Password == "" {
			v, err := promptPassword("JetKVM password")
			if err != nil {
				return Credentials{}, err
			}
			creds.Password = v
		}
	}
	return creds, nil
}

// GetJetKVMClient builds an authenticated JetKVM client from creds.
//
// TLS: the Mini presents a self-signed certificate when HTTPS is enabled. When
// creds.Insecure is false the client first verifies it; if (and only if) that
// fails with an x509/certificate error, a warning is printed and the login is
// retried with insecure TLS. KVM_TLS_STRICT=1 disables that fallback.
func GetJetKVMClient(creds Credentials) (*jetkvm.Client, error) {
	url := strings.TrimSpace(creds.URL)
	if url == "" {
		return nil, errors.New("no KVM URL configured: pass --url, set KVM_URL/GLKVM_URL, " +
			"add env/GLKVM_URL to gopass, or run 'kvm-cli config set url <url>'")
	}
	if creds.Password == "" {
		return nil, errors.New("no password configured: pass --password, set KVM_PASSWORD/GLKVM_PASSWORD, " +
			"add env/GLKVM_PASSWORD to gopass, or run 'kvm-cli config set password <password>'")
	}

	opts := jetkvm.Options{Timeout: creds.Timeout, Insecure: creds.Insecure}
	client := jetkvm.NewClient(url, creds.Username, creds.Password, opts)

	if err := loginJetKVM(client, creds.Timeout); err == nil {
		return client, nil
	} else if creds.Insecure || !isCertError(err) || tlsStrict() {
		return nil, fmt.Errorf("login to %s failed: %w", redact.URL(url), err)
	} else {
		fmt.Fprintf(os.Stderr, "warning: TLS certificate verification failed for %s (%s); "+
			"retrying with insecure TLS (set KVM_TLS_STRICT=1 to require a valid certificate)\n",
			redact.URL(url), certReason(err))
	}
	opts.Insecure = true
	client = jetkvm.NewClient(url, creds.Username, creds.Password, opts)
	if err := loginJetKVM(client, creds.Timeout); err != nil {
		return nil, fmt.Errorf("login to %s failed: %w", redact.URL(url), err)
	}
	return client, nil
}

// loginJetKVM authenticates against a JetKVM Mini with a bounded timeout.
func loginJetKVM(client *jetkvm.Client, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return client.Login(ctx)
}

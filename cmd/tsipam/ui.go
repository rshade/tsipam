package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/rshade/tsacl/pkg/policycore/sanitize"

	"github.com/rshade/tsipam/internal/redact"
)

const (
	commandUI       = "ui"
	defaultUIListen = "127.0.0.1:0"
)

func newUICommand(state *commandState) *cobra.Command {
	var listen, tailnetFlag string
	const short = "Serve the registry as web pages on this machine until interrupted."
	cmd := &cobra.Command{
		Use:   commandUI,
		Short: short,
		Long: short + "\n\n" +
			"Listens on the loopback addresses, prints the address to open, and serves one registry\n" +
			"tailnet as read-only web pages. The address holds a host name under localhost and a\n" +
			"secret, both made for this run: whoever has it reads what you can, so do not share it.\n" +
			"The command ends when interrupted or terminated, or when its terminal closes. Pages\n" +
			"read the registry only, never the tailnet, so no credentials are needed.",
		Args: cobra.NoArgs, SilenceErrors: true, SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return executeUI(cmd, state, listen, tailnetFlag)
		},
	}
	cmd.Flags().StringVar(&listen, "listen", defaultUIListen,
		"127.0.0.1 or [::1] and a port, listened on at both; port 0 picks a free one")
	addRegistryFlags(cmd, &tailnetFlag)
	return cmd
}

func executeUI(cmd *cobra.Command, state *commandState, listen, tailnetFlag string) error {
	defer failWritesToClosedPipes()()
	tailnet := resolveTailnetWithEnv(tailnetFlag, state.getenv)
	outputSanitizer, err := state.outputSanitizer(tailnet)
	if err != nil {
		return err
	}
	address, err := parseListenAddress(listen)
	if err != nil {
		return err
	}
	target, err := state.registryTarget(cmd)
	if err != nil {
		return err
	}
	redaction, err := redact.NewSet(state.sanitizeResolution.Level, state.getenv(sanitize.KeyEnv))
	if err != nil {
		return err
	}
	ctx, stop := untilToldToStop(cmd.Context())
	defer stop()
	return target.serveWeb(ctx, webPages{
		tailnet: tailnet, listen: address, redaction: redaction,
		announce: func(url string) error {
			output := newOutput(commandUI, statusOK, "", tailnet)
			output.URL = url
			output.messageBuilder = uiMessage
			return emitOutput(cmd, output, outputSanitizer)
		},
	})
}

// uiMessage is built after sanitization, so no replacement can reach into the
// address and break its secret.
func uiMessage(o *outputEnvelope) string {
	message := "serving the registry at " + o.URL + "; press Ctrl-C to stop"
	if o.rehearsed {
		return "dry run: would change nothing: " + message
	}
	return message
}

// failWritesToClosedPipes makes a write to stdout or stderr whose reader has
// left return an error, where it would otherwise kill the process before it
// cleans up. A run outlives a pager or a log reader. The returned function
// restores the default.
func failWritesToClosedPipes() func() {
	// Nothing reads the channel: being notified is what changes the behavior.
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGPIPE)
	return func() { signal.Stop(signals) }
}

// untilToldToStop ends the run when the process is terminated or its terminal
// closes; main already ends it on an interrupt. A hangup the caller chose to
// ignore, as nohup does, stays ignored.
func untilToldToStop(ctx context.Context) (context.Context, context.CancelFunc) {
	signals := []os.Signal{syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) {
		signals = append(signals, syscall.SIGHUP)
	}
	return signal.NotifyContext(ctx, signals...)
}

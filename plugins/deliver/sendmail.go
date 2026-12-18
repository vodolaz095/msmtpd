package deliver

import (
	"context"
	"log"
	"os/exec"
	"strings"

	"github.com/vodolaz095/msmtpd"
)

// good read - https://man.archlinux.org/man/sendmail.8.en

// SendmailOptions defines how we start sendmail executable
type SendmailOptions struct {
	// PathToExecutable
	PathToExecutable string
	// UseMinusTFlag
	UseMinusTFlag bool
}

// ViaSendmail sends email message via sendmail command
func ViaSendmail(opts *SendmailOptions) msmtpd.DataHandler {
	if opts.PathToExecutable == "" {
		executablePath, lErr := exec.LookPath("sendmail")
		if lErr != nil {
			log.Fatalf("%s : while finding path to sendmail executable", lErr)
		}
		opts.PathToExecutable = executablePath
	}
	return func(ctx context.Context, tr *msmtpd.Transaction) error {
		if tr.IsFlagSet(DiscardFlag) {
			tr.LogInfo("Message was discarded, nothing is send via %s", opts.PathToExecutable)
			return nil
		}

		var err error
		var args []string
		var recipients []string
		tr.LogDebug("Preparing to start sendmail executable at %s...", opts.PathToExecutable)
		if tr.MailFrom.Name != "" {
			args = append(args, "-F "+tr.MailFrom.Name)
		}
		args = append(args, "-f "+tr.MailFrom.Address)
		if opts.UseMinusTFlag {
			args = append(args, "-t")
		} else {
			if len(tr.Aliases) > 0 {
				for i := range tr.Aliases {
					recipients = append(recipients, tr.Aliases[i].Address)
				}
			} else {
				for i := range tr.RcptTo {
					recipients = append(recipients, tr.RcptTo[i].Address)
				}
			}
			args = append(args, strings.Join(recipients, ","))
		}
		cmd := exec.CommandContext(ctx, opts.PathToExecutable, args...)
		tr.LogDebug("Preparing to execute %s...", cmd.String())
		inputPipe, err := cmd.StdinPipe()
		if err != nil {
			tr.LogError(err, "while opening pipe to command stdin")
			return TemporaryError
		}
		_, err = tr.Write(ctx, inputPipe)
		if err != nil {
			tr.LogError(err, "while writing data into command stdin pipe")
			return TemporaryError
		}
		output, err := cmd.CombinedOutput()
		if err != nil {
			tr.LogError(err, "while executing sendmail command")
			return TemporaryError
		}
		tr.LogDebug("Sendmail output is %s", string(output))
		if cmd.ProcessState.Success() {
			return nil
		}
		return TemporaryError
	}
}

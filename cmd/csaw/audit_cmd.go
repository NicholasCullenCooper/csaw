package main

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/NicholasCullenCooper/csaw/internal/audit"
	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
)

func newAuditCommand() *cobra.Command {
	var strict bool
	var initPolicy bool
	var forceInit bool
	var lockOnly bool
	var policyFile string
	var expectDigest string

	cmd := &cobra.Command{
		Use:   "audit [path]",
		Short: "Check the mounted context, or the lock, against project policy",
		Long: `Check a project's AI context against .csaw/policy.yml.

By default audit inspects what is mounted on this machine: that the files are
healthy, that they match .csaw/lock.yml, and that they obey the policy.

With --lock it inspects .csaw/lock.yml alone. That needs no sources and no
network, so it is the check to run in CI on every pull request: it answers
whether the context the project has committed to is allowed.

A project's policy travels in the same pull request as the lock, so a change
to one can loosen the other. --policy <file> checks against a policy kept
where that pull request cannot write, in place of the project's own: the
base branch's copy, or a file from a repository your organization owns.

  git show origin/main:.csaw/policy.yml > "$RUNNER_TEMP/policy.yml"
  csaw audit --lock --strict --policy "$RUNNER_TEMP/policy.yml"

An organization policy is checked as well as the project's, never in its
place, so a project can add rules and cannot take any away. csaw reads one
from /etc/csaw/policy.yml (%ProgramData%\csaw\policy.yml on Windows) and
one more from the file CSAW_ORG_POLICY names.

--expect-digest <digest> fails unless the lock is the one whose digest you
kept (csaw lock digest prints it): the lock that was approved, and no other.

Exit status is non-zero when any finding is an error, and with --strict when
any finding is a warning.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			target := "."
			if len(args) == 1 {
				target = args[0]
			}

			projectRoot, err := runtime.FindRepoRoot(target)
			if err != nil {
				return err
			}
			// The project audited may not be the one csaw was run in.
			if err := refuseTrackedLocalState(projectRoot); err != nil {
				return err
			}

			if isDryRun(cmd) && !initPolicy {
				return usageError(errors.New("csaw audit changes nothing unless it is given --init, so --dry-run goes with --init"))
			}
			if initPolicy {
				if strict || lockOnly || policyFile != "" || expectDigest != "" {
					return usageError(errors.New("--init cannot be combined with --strict, --lock, --policy, or --expect-digest"))
				}
				if isDryRun(cmd) {
					relative := audit.PolicyDirName + "/" + audit.PolicyFileName
					step := planStep{Action: "write", Path: relative, Detail: "a starter policy that sets no rules yet"}
					existing, found, err := audit.ExistingPolicyPath(projectRoot)
					if err != nil {
						return err
					}
					if found {
						if !forceInit {
							return fmt.Errorf("%s already exists; rerun with --force to overwrite", existing)
						}
						relative = audit.PolicyDirName + "/" + filepath.Base(existing)
						step = planStep{Action: "replace", Path: relative, Detail: "with a starter policy that sets no rules yet"}
					}
					showPlan(cmd, []planStep{step}, map[string]any{"policy": relative})
					return nil
				}
				policyPath, created, err := audit.InitPolicy(projectRoot, audit.InitOptions{Force: forceInit})
				if err != nil {
					return err
				}
				action := "created"
				if !created {
					action = "updated"
				}
				setResult(map[string]any{"policy": policyPath, "created": created})
				fmt.Fprintf(cmd.OutOrStdout(), "%s %s\n", action, policyPath)
				fmt.Fprintln(cmd.OutOrStdout(), "It sets no rules yet, and csaw audit warns until it does: fill in the lists that apply to this project, then commit it.")
				return nil
			}

			options := audit.Options{PolicyPath: policyFile}
			if expectDigest != "" {
				if options.ExpectDigest, err = lock.ParseDigest(expectDigest); err != nil {
					return usageError(err)
				}
			}
			var report audit.Report
			if lockOnly {
				report, err = audit.RunLockWith(projectRoot, options)
			} else {
				var paths runtime.Paths
				paths, err = runtime.ResolvePaths()
				if err != nil {
					return err
				}
				report, err = audit.RunWith(projectRoot, paths, options)
			}
			if err != nil {
				return err
			}

			if wantsJSON(cmd) {
				content, err := audit.RenderJSON(report)
				if err != nil {
					return err
				}
				if err := emitRaw(cmd, content); err != nil {
					return err
				}
			} else {
				fmt.Fprintln(cmd.OutOrStdout(), audit.RenderText(report))
			}

			if report.Failed(strict) {
				return findingsError("audit.failed", errors.New(report.FailureSummary(strict)))
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&strict, "strict", false, "fail on warnings as well as errors")
	cmd.Flags().BoolVar(&lockOnly, "lock", false, "check .csaw/lock.yml against the policy without looking at what is mounted")
	cmd.Flags().StringVar(&policyFile, "policy", "", "check against this policy file in place of the project's .csaw/policy.yml")
	cmd.Flags().StringVar(&expectDigest, "expect-digest", "", "fail unless .csaw/lock.yml has this digest (csaw lock digest prints it)")
	cmd.Flags().BoolVar(&initPolicy, "init", false, "write a starter .csaw/policy.yml")
	cmd.Flags().BoolVar(&forceInit, "force", false, "overwrite an existing audit policy when used with --init")
	return cmd
}

package main

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/NicholasCullenCooper/csaw/internal/audit"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
)

func newAuditCommand() *cobra.Command {
	var strict bool
	var jsonOut bool
	var initPolicy bool
	var forceInit bool
	var lockOnly bool
	var policyFile string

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

			if initPolicy {
				if jsonOut || strict || lockOnly || policyFile != "" {
					return errors.New("--init cannot be combined with --json, --strict, --lock, or --policy")
				}
				policyPath, created, err := audit.InitPolicy(projectRoot, audit.InitOptions{Force: forceInit})
				if err != nil {
					return err
				}
				action := "created"
				if !created {
					action = "updated"
				}
				fmt.Fprintf(cmd.OutOrStdout(), "%s %s\n", action, policyPath)
				fmt.Fprintln(cmd.OutOrStdout(), "It sets no rules yet, and csaw audit warns until it does: fill in the lists that apply to this project, then commit it.")
				return nil
			}

			var report audit.Report
			if lockOnly {
				report, err = audit.RunLockWith(projectRoot, audit.Options{PolicyPath: policyFile})
			} else {
				var paths runtime.Paths
				paths, err = runtime.ResolvePaths()
				if err != nil {
					return err
				}
				report, err = audit.RunWith(projectRoot, paths, audit.Options{PolicyPath: policyFile})
			}
			if err != nil {
				return err
			}

			if jsonOut {
				content, err := audit.RenderJSON(report)
				if err != nil {
					return err
				}
				if _, err := cmd.OutOrStdout().Write(content); err != nil {
					return err
				}
			} else {
				fmt.Fprintln(cmd.OutOrStdout(), audit.RenderText(report))
			}

			if report.Failed(strict) {
				return errors.New(report.FailureSummary(strict))
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&strict, "strict", false, "fail on warnings as well as errors")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit a JSON audit report")
	cmd.Flags().BoolVar(&lockOnly, "lock", false, "check .csaw/lock.yml against the policy without looking at what is mounted")
	cmd.Flags().StringVar(&policyFile, "policy", "", "check against this policy file in place of the project's .csaw/policy.yml")
	cmd.Flags().BoolVar(&initPolicy, "init", false, "write a starter .csaw/policy.yml")
	cmd.Flags().BoolVar(&forceInit, "force", false, "overwrite an existing audit policy when used with --init")
	return cmd
}

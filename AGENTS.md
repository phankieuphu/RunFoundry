# Agent instructions

## Git

- Treat `main`, `master`, and `develop` as protected branches.
- Never force-push to a protected branch. This includes `--force`, `--force-with-lease`, and a refspec prefixed with `+`.
- Never delete a protected branch on a remote or bypass its push checks.
- Use a feature branch and a pull request for changes destined for a protected branch. If a push is rejected, inspect the remote history before proceeding.
- Preserve existing user changes in the working tree.

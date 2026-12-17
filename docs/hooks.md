# Repository hooks

The PreToolUse push guard in `.claude/hooks/push-guard.sh` checks Bash and PowerShell commands
before they run. It refuses pushes to main or tags, force pushes, `git tag` and `gh release` in
every form, automatic or administrative PR merges, and `gh api` calls that write releases, refs,
branches, file contents, merges or rulesets. A refusal exits 2 and prints a one-line reason. The
hook and its tests are adanext-exec's files, unchanged: fix the guard there and copy both.

`.claude/settings.json` registers it with `"onFailure": "block"`, so a guard that cannot start or
runs out of time blocks the command. Claude Code reads that setting from version 2.1.295 on; an
older version lets the command run.

A destination is read as git reads it: `heads/main` is main, `tags/x` a tag. A change the command
makes before it pushes counts. After a `git config` write a push is refused, unless the key cannot
move it (`user.email`); after a checkout the push is checked from the new branch. A `GIT_` variable
is refused, apart from a few that can neither redirect git nor run a command (`GIT_TRACE`); beside
git or gh, so is a home variable, other than to read it. A branch is deleted by its full name (`git
push origin --delete refs/heads/old`), as a short one can delete a tag. A `cd` counts until the end
of its subshell, pipeline part or background job.

Text that a shell reads is checked as commands: `sh -c`, here-strings, heredocs and pipes into a
shell, `$SHELL`, `source /dev/stdin`, `eval`, `xargs`, and what `ssh` runs. A program named by a
variable is refused when a push, tag, release or merge follows. `xargs git` must name its
subcommand. Other heredoc text, PowerShell here-strings and commit messages stay text.

Refused because the hook cannot read them faithfully: JSON escapes it does not decode, a carriage
return in a Bash command, `$'\x..'` escapes and `{a..b}` sequences joined to a word beside git, `<<`
after `$[`, and a GraphQL query that comes from a file, the standard input, a variable or a command,
unless the command spells a query.

It does not see scripts, git hooks or gh extensions that a command runs, or what a program builds
while it runs, such as a PowerShell script block made from a string. A command for `ssh` is read
with this machine's checkout, so a bare `git push` there is judged by the branch here. The ruleset
on `main` is the guard; this is a second layer.

Run `sh .claude/hooks/push-guard.test.sh` for the regressions. The public-only CI matrix runs all
hook tests on GitHub-hosted Linux, Windows and macOS runners.

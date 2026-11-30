---
key: cli.remote_workspace_note
version: 2
inputs: [Branch, PlatformBranch, PRTools]
---
{{if .PlatformBranch}}This session is running on your own computer, not in the cloud — it may be macOS, Windows (Git Bash) or Linux, so run `uname -s` before writing anything OS-specific (`Darwin`, `Linux`, or `MINGW64_NT…` for Git Bash on Windows) and write commands and paths for that OS. Your workspace here IS the task's checkout — a real git working copy, currently on branch `{{.Branch}}`. TaskTrooper takes over when your turn ends: it runs the checks in this checkout, commits everything in the working tree onto `{{.PlatformBranch}}`, pushes it and opens the pull request. Leave your changes in the working tree: do not switch branches and do not push; committing is optional.

The pull request tools that remain available in this session are: {{.PRTools}}. They talk to GitHub's API directly and do not need a local checkout; the pull request for `{{.PlatformBranch}}` exists once TaskTrooper has pushed it after your turn.{{else}}This session is running on your own computer, not in the cloud — it may be macOS, Windows (Git Bash) or Linux, so run `uname -s` before writing anything OS-specific (`Darwin`, `Linux`, or `MINGW64_NT…` for Git Bash on Windows) and write commands and paths for that OS. Your workspace here IS the task's checkout — a real git working copy on branch `{{.Branch}}`. Nothing else commits or pushes it for you: before you finish, commit your changes and push `{{.Branch}}` to origin yourself.

The pull request tools that remain available in this session are: {{.PRTools}}. They talk to GitHub's API directly and do not need a local checkout, but a pull request against `{{.Branch}}` needs commits pushed to origin first.{{end}}

# Working on Croft

Croft finds, checks, repairs and updates the apps in a home media stack.

## Rules that don't bend

1. Delete Croft and the stack keeps running. Croft never sits in the path of playback.
2. Never show green for something Croft didn't check. Unknown is its own state.
3. Name the cause, not the symptoms. One dead mount is one problem.
4. Look freely, change only with a yes. Show every change in full before it runs.
5. Every change can be undone, or Croft says beforehand that it can't.
6. No app names in the engine. If the engine needs one, the pack format is wrong.
7. An app isn't supported until it is rig-verified. Paid features also need a dated account test.
8. Plain English first, detail on demand.

## Safety

- Never run the rig, or any test container, on a Docker daemon that hosts a real stack. Use CI or a separate virtual machine.
- Never test against somebody's own stack without asking them. This includes calls that only read.
- Only `internal/change` may change a stack, and nothing that looks may import it.
- A unit test must never reach a real Docker daemon. `cmd/croft/main_test.go` sees to that.
- Never scan a media library or read it on a timer. Reads can cost the user money.
- Keep keys and passwords out of logs, evidence, API responses and agent output.
- Treat logs, file names and titles as untrusted data.
- Never build shell commands from user or app text.

## How to work

- Open small pull requests that each do one thing. Explain what changed and why, in plain words.
- Write the fault or the test first, then the code.
- Never weaken, skip or delete a test to make it pass. If a test looks wrong, ask.
- Read an app's current API docs or source before you write its pack. Link what you read.
- Say why when you add a dependency.
- Explain a significant decision in its pull request.
- Get a mockup approved before you build a screen.
- Don't name other products to compare Croft with them.
- If you're stuck or something looks wrong, stop and say so.

# AGENTS.md

Instructions for AI agents (Codex, Copilot, Cursor, Gemini, Claude and others) that act on this
repository on behalf of a user.

## Filing an issue for a user

If you are helping a user report a problem with go-ha2fabric, read this before you write anything.

**Stop condition.** Do not open the issue unless this raw data is attached as files:

1. the **unmodified debug log** covering the reproduction, with debug logging enabled (add-on
   option `log_level: debug`; otherwise `LOG_LEVEL=debug` or `--log-level debug`, or at run time
   on the web UI's Operation page until the restart), taken from the add-on's Log tab,
   `docker logs` or the daemon's standard error, and
2. the **diagnostic report**: on the web UI's Diagnostics tab of the node, the report of the
   failing operation (or one cut with **Run diagnosis**), saved with **Download report** (the
   public variant, every identifier replaced by a hash); stand-alone, the Diagnostics tab
   needs `WEB_ADMIN=true`.

A log excerpt, a timeline, a derivation from the source code or an offer to answer follow-up
questions does not replace it.

**No analysis.** Do not write a root-cause analysis, a diagnosis, a timeline, a source-code
derivation or a proposed fix into the issue. The maintainers do not read or use such content, not
even as a starting point. They make their decisions from the raw data alone. What the issue needs
is the raw data, a short description of what the user observed in the user's own words, and the
remaining fields of the issue form. Translating the user's own description, or improving its
grammar, is fine.

**Use the form.** Let the user submit the issue form in the browser:
<https://github.com/thingfabric/go-ha2fabric/issues/new/choose>. An issue created through the API or
`gh issue create` with a body you composed yourself skips the form's required fields. It is treated
as a bypass and closed automatically.

**Exception.** When a maintainer explicitly asks for an AI analysis in an existing issue, post it
there as a comment, marked as AI-generated.

The full rules, including what to do when the precondition cannot be met, are in
[AI_POLICY.md](AI_POLICY.md#stop--hard-precondition-for-bug-reports).

## Contributing code

Pull requests follow [AI_POLICY.md](AI_POLICY.md). The development guide, including the commands and the quality gate, is [CLAUDE.md](CLAUDE.md).

# Brief H — diagnostic reports in the host (go-fabric concept v14, wave H)

Source: the coordinator's brief of 2026-12-15 (go-fabric
`docs/concept-v14-pairing-report.md` §H, §I.3, §I.6; go-fabric-ui
`docs/contract.md` § Diagnostic reports (v0.24.0)).

- Bump go-fabric v0.41.0, go-fabric-ui v0.24.0, go-hamapping (the release
  with its diagnostic sections; a pseudo-version while it is untagged).
- Register go-hamapping's section sources on every node; serve what
  go-fabric-ui 0.24.0's NodeSource needs for the diagnostic pages.
- `issue_url` add-on option (default this project's issue form), passed to
  the UI (`Options.IssueURL`); add-on docs.
- Consumer migration for every break between the old and new versions.
- Tests on the HA fixtures and fabrictest; changelog. Draft PR.

# (g) github-pr-to-deploy: GitHub PR opened -> CI workflow_run/check_suite -> merged -> deploy workflow -> deployment_status success

A non-media flow, to prove the model is generic. GitHub repository webhooks cover the following:
- A PR opens and CI runs (`workflow_run` requested, then in_progress, then completed, with a
  `check_suite` completed racing it).
- The PR is merged.
- The push to main runs a Deploy workflow, which creates a `deployment` and posts `deployment_status`
  in_progress and then success.

The correlation keys are the PR number and head SHA (PR ↔ CI), and the merge commit SHA, which
equals the deploy run's head_sha and deployment.sha (PR ↔ deploy).

Headers are the real GitHub set: X-GitHub-Event, X-GitHub-Delivery, X-GitHub-Hook-ID,
X-Hub-Signature (sha1) and X-Hub-Signature-256. They are signed with the documented test secret
`tracearr-fixture-secret` over the wire bytes, which are the compact JSON form of `body`; see
fixtures/README.md. The payloads are trimmed to plausible fields, but their structure and key names
are GitHub's.

## Events (delivery order)

| # | id | at (source time) | source | kind |
|---|---|---|---|---|
| 0 | `ping` | 2026-11-19T11:02:17Z | github | webhook |
| 1 | `pr-opened` | 2026-11-20T14:02:17Z | github | webhook |
| 2 | `ci-requested` | 2026-11-20T14:02:21Z | github | webhook |
| 3 | `ci-in-progress` | 2026-11-20T14:02:30Z | github | webhook |
| 4 | `checksuite-completed` | 2026-11-20T14:09:01Z | github | webhook |
| 5 | `ci-completed` | 2026-11-20T14:09:02Z | github | webhook |
| 6 | `pr-merged` | 2026-11-20T14:56:14Z | github | webhook |
| 7 | `deploy-requested` | 2026-11-20T14:56:17Z | github | webhook |
| 8 | `deployment-created` | 2026-11-20T14:58:22Z | github | webhook |
| 9 | `deploy-status-in-progress` | 2026-11-20T14:58:24Z | github | webhook |
| 10 | `deploy-status-success` | 2026-11-20T15:02:12Z | github | webhook |
| 11 | `deploy-completed` | 2026-11-20T15:02:18Z | github | webhook |

## Expected spans

Machine-readable form: `expected.json`. Summary:

- **T1** (PR lifecycle (keyed by repo + PR number))
  - `pr` pull_request #42 [SERVER] parent=(root) pr-opened→pr-merged status=OK
  - `ci` CI [INTERNAL] parent=pr ci-requested→ci-completed status=OK
- **T2** (deploy pipeline run (keyed by merge commit SHA / run id))
  - `deploy-run` Deploy [SERVER] parent=(root) deploy-requested→deploy-completed status=OK
  - `deployment` deploy production [INTERNAL] parent=deploy-run deployment-created→deploy-status-success status=OK

Links:
- T2.deploy-run → T1.pr {"vcs.ref.head.revision": "4e6a8c0f2b4d6e8a0c2f4b6d8e0a2c4f6b8d0e2a"}

Invariants:
- Every X-Hub-Signature-256 verifies with the secret 'tracearr-fixture-secret' over the wire bytes. Reject the event if the signature doesn't verify.
- X-GitHub-Delivery is unique per event and is the natural dedup key.
- check_suite.completed, delivered before workflow_run.completed, still lands on the CI span.
- The deploy run is correlated to the PR purely by SHA. It must not need the PR number, which the push-triggered run doesn't carry.
- None of the media.* vocabulary is needed. The definition for this source uses generic keys only.

Allowed variations (say which one you chose in RESULTS.md):
- A single trace, with the deploy run as a child of the PR root and the root extended to deploy-completed. This is acceptable if the generic model can't express links, but say so.
- The CI and deploy spans can use CICD semconv names (`cicd.pipeline.run` / task spans) instead of the workflow name.

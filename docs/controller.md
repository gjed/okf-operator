# Controller

`okf-operator controller` runs the pipeline as a Kubernetes operator. It is level-triggered: a GitHub webhook only queues a `Source`, every run diffs from the cursor on `kb-state` to the source HEAD, and a periodic requeue covers lost events. There is no event bus and no workflow engine.

## Install

```bash
helm install okf-operator oci://ghcr.io/gjed/charts/okf-operator \
  --version 1.2.3 --namespace okf-operator --create-namespace -f values.yaml
```

The chart and the image are published under the same release version, and the chart runs the image of its own version unless `image.tag` says otherwise. Pin `--version` to a release. The chart installs the CRDs, a one-replica Deployment, the webhook Service, a ServiceAccount with its RBAC, and optionally an Ingress and a NetworkPolicy. [`deploy/samples`](../deploy/samples/knowledgebase.yaml) is a `KnowledgeBase`, a `Source` and the Secrets they reference.

The chart never creates a Secret and has no credential in its values. Create the Secrets your `KnowledgeBase`s reference, then list them under `secrets` so the controller may read them; the Secret rules below say how.

Helm applies the CRDs only on `helm install`, never on `helm upgrade`. After upgrading to a release that changes the CRDs, apply them yourself:

```bash
helm show crds oci://ghcr.io/gjed/charts/okf-operator --version 1.2.4 | kubectl apply --server-side -f -
```

Without Helm, create the namespace (`kubectl create namespace okf-operator`), then render the chart and apply the output; the CRDs come from `helm show crds` as above:

```bash
helm template okf-operator oci://ghcr.io/gjed/charts/okf-operator \
  --version 1.2.3 --namespace okf-operator -f values.yaml | kubectl apply -n okf-operator -f -
```

To move a cluster that applied the removed `deploy/controller` manifests by hand, delete their objects first, because `helm install` refuses to take over objects it did not create. Keep the namespace, the CRDs and your `KnowledgeBase`, `Source` and Secret resources; the chart's `crds/` skips CRDs that already exist.

```bash
kubectl -n okf-operator delete deployment/okf-operator service/okf-operator-webhook serviceaccount/okf-operator \
  role/okf-operator-leader-election rolebinding/okf-operator-leader-election \
  role/okf-operator-secrets rolebinding/okf-operator-secrets
kubectl delete clusterrole/okf-operator clusterrolebinding/okf-operator
```

Delete `role/okf-operator-secrets` and its binding in every other namespace where you repeated them, then install the chart and list those Secrets under `secrets`. The controller is down until the install finishes; runs resume from the cursors on `kb-state`.

The Deployment runs one replica with the `Recreate` strategy, a non-root user, a read-only root filesystem, no capabilities and the `RuntimeDefault` seccomp profile. None of this is a value: a change would break leader election or the hardening.

### Values

| Value                                                       | Default                         | Description                                                                          |
| ----------------------------------------------------------- | ------------------------------- | ------------------------------------------------------------------------------------ |
| `image.repository`                                          | `ghcr.io/gjed/okf-operator`     | Image                                                                                |
| `image.tag`                                                 | chart `appVersion`              | Image tag                                                                            |
| `image.pullPolicy`                                          | `IfNotPresent`                  |                                                                                      |
| `imagePullSecrets`                                          | `[]`                            | Pull Secrets, by name                                                                |
| `serviceAccount.create`                                     | `true`                          | Create the ServiceAccount; with `false`, `serviceAccount.name` names an existing one |
| `serviceAccount.name`                                       | release name                    |                                                                                      |
| `serviceAccount.annotations`                                | `{}`                            |                                                                                      |
| `workloadIdentity.enabled`                                  | `false`                         | Allow [workload identity](#workload-identity) instead of model API keys              |
| `discovery.enabled`                                         | `false`                         | Allow [discovery](#discovery): `create` and `delete` on `sources`                    |
| `secrets`                                                   | `[]`                            | `{namespace, names}` entries; the controller may `get` exactly these Secrets         |
| `otlpEndpoint`                                              | empty                           | Sets `OTEL_EXPORTER_OTLP_ENDPOINT`; empty exports nothing                            |
| `env`                                                       | `[]`                            | Extra environment variables, for example `GITHUB_API_URL`                            |
| `extraArgs`                                                 | `[]`                            | Arguments after `controller`, see the flags below                                    |
| `tmpSizeLimit`                                              | `1Gi`                           | Size limit of `/tmp`, where each run's checkout lives                                |
| `resources`                                                 | 50m CPU, 128Mi to 512Mi         |                                                                                      |
| `podAnnotations`, `nodeSelector`, `tolerations`, `affinity` | empty                           | Scheduling and metadata                                                              |
| `service.port`                                              | `80`                            | Port of the webhook Service                                                          |
| `ingress.enabled`                                           | `false`                         | Expose `/webhook`                                                                    |
| `ingress.className`, `ingress.annotations`                  | empty                           |                                                                                      |
| `ingress.host`                                              | empty                           | Required when the Ingress is enabled                                                 |
| `ingress.tlsSecretName`                                     | empty                           | Existing TLS Secret; empty renders no TLS block                                      |
| `networkPolicy.enabled`                                     | `false`                         | Create the NetworkPolicy, see below                                                  |
| `networkPolicy.ingress.from`                                | `[]`                            | Peers that may reach the webhook port; empty allows any source                       |
| `networkPolicy.egress.dns`                                  | `kube-dns` in `kube-system`     | Peers of the DNS server, port 53                                                     |
| `networkPolicy.egress.kubeApi`                              | `0.0.0.0/0`, ports 443 and 6443 | CIDRs and ports of the Kubernetes API server                                         |
| `networkPolicy.egress.https.cidrs`                          | `0.0.0.0/0`                     | CIDRs allowed on TCP 443: the GitHub API and the model endpoint                      |
| `networkPolicy.egress.extraRules`                           | `[]`                            | Raw egress rules, for example an in-cluster model endpoint or an OTLP collector      |

### NetworkPolicy

A NetworkPolicy cannot match host names, so the GitHub API and the model endpoint can only be limited by address. GitHub publishes the API ranges at `https://api.github.com/meta` and they change, so the chart cannot embed them: the default allows TCP 443 to any address, and the policy holds egress to DNS, the API server and HTTPS until you narrow `networkPolicy.egress.https.cidrs` to GitHub's ranges and your model provider's. Narrow `networkPolicy.egress.kubeApi.cidrs` to the API server's address at the same time, or leave it open. A model endpoint on another port, in the cluster or not, such as the `ollama.models:11434` of the examples below, needs a rule in `networkPolicy.egress.extraRules`. The policy needs a CNI that enforces NetworkPolicy.

| Flag                          | Default | Description                                                           |
| ----------------------------- | ------- | --------------------------------------------------------------------- |
| `--webhook-bind-address`      | `:8080` | Webhook receiver, `POST /webhook`                                     |
| `--health-probe-bind-address` | `:8081` | `/healthz` and `/readyz`                                              |
| `--leader-elect`              | `true`  | One active replica through a Lease                                    |
| `--leader-election-namespace` | Pod's   | Namespace of the Lease                                                |
| `--namespace`                 | all     | Watch only this namespace                                             |
| `--concurrency`               | `4`     | Most Sources run at once; Sources of one knowledge repo never overlap |

`GITHUB_API_URL` overrides the GitHub API base URL. Telemetry uses the `OTEL_*` variables, as for every command.

## Resources

Group `okf.dev`, version `v1alpha1`. Both kinds are namespaced; a `Source` refers to a `KnowledgeBase` in its own namespace.

```yaml
apiVersion: okf.dev/v1alpha1
kind: KnowledgeBase
metadata:
  name: knowledge
spec:
  repository: example-org/knowledge
  writer:
    appSecretRef: {name: knowledge-writer-app}
    model:
      baseURL: http://ollama.models:11434/v1
      name: qwen3:8b
      apiKeySecretRef: {name: knowledge-writer-model}   # optional
  reviewer:
    appSecretRef: {name: knowledge-review-app}
    model:
      baseURL: http://ollama.models:11434/v1
      name: qwen2.5:7b
  webhookSecretRef: {name: knowledge-webhook}
  limits:                     # optional
    maxPages: 10              # default
    maxTokensPerPage: 16000   # default
  discovery:                  # optional, see Discovery
    owner: example-org
    topics: [okf]
---
apiVersion: okf.dev/v1alpha1
kind: Source
metadata:
  name: api
spec:
  repository: example-org/api
  knowledgeBaseRef: {name: knowledge}
  requeueInterval: 1h       # default
  reconcileInterval: 168h   # default, weekly; 0s disables the schedule, not recovery
```

A model on the Claude API may set `federation` instead of `apiKeySecretRef`, see [Workload identity](#workload-identity):

```yaml
model:
  baseURL: https://api.anthropic.com/v1
  name: claude-sonnet-5
  federation:
    ruleID: fdrl_EXAMPLE
    organizationID: 00000000-0000-0000-0000-000000000000
    serviceAccountID: svac_EXAMPLE           # optional
    workspaceID: wrkspc_EXAMPLE              # only if the rule covers several
    audience: https://api.anthropic.com      # default
```

`limits` bounds the model work of one run, see [Budget](write.md#budget). Both values are at least 1.

- `maxPages`: the most `update` and `create` pages in one run. A reconcile over it runs [in batches](#batches). A `plan` run over it fails at `write` and starts such a reconcile, see [Recovery](#recovery). A [repair](state.md#repairing-a-bot-pr) of a conflicting bot PR regenerates at most this many pages and drops the rest. A [rebuild on request](state.md#rebuilding-a-bot-pr-on-request) also writes at most this many; the others keep the version they have in the PR.
- `maxTokensPerPage`: the most tokens for one page, for `write` and for `review`; the review prompt holds the page before and after plus the diffs. A page over it is dropped with `over_budget` and the others are proposed. Raising the limit retries those pages without waiting for the schedule: the next run of each `Source` that has one, at most `requeueInterval` later, is a reconcile, see [Source status](#source-status). What the prompt does not use is sent to the model endpoint as `max_tokens`, so a limit above the model's context window or output cap can make the endpoint reject the call.

After upgrading from a release without `limits`, apply the CRDs, see [Install](#install).

Secrets are referenced by name only and hold fixed keys:

| Secret                  | Keys                    |
| ----------------------- | ----------------------- |
| `writer.appSecretRef`   | `app-id`, `private-key` |
| `reviewer.appSecretRef` | `app-id`, `private-key` |
| `model.apiKeySecretRef` | `api-key`               |
| `webhookSecretRef`      | `secret`                |

The controller reads Secrets with `get` only, uncached, so its Role can list them by `resourceNames`. List every Secret your `KnowledgeBase`s reference in the `secrets` value, in the namespace of the `KnowledgeBase`; the chart renders one Role and RoleBinding per namespace, and no `list` or `watch`:

```yaml
secrets:
  - namespace: team-a        # defaults to the release namespace
    names:
      - knowledge-writer-app
      - knowledge-writer-model
      - knowledge-webhook
```

A Secret that is not listed fails the run with `CredentialsFailed`. Name each namespace once: two entries for one namespace fail the install. An entry with no `names` fails the install, because an empty `resourceNames` would grant every Secret in the namespace.

### Source status

| Field                      | Meaning                                                                                                                       |
| -------------------------- | ----------------------------------------------------------------------------------------------------------------------------- |
| `conditions[Ready]`        | `True` after a successful run; `False` with the redacted error and reason `<Stage>Failed`, or `ReconcileRequired` (see below) |
| `conditions[Reconciled]`   | The same for the last reconcile run only: a failure stays `False` until a reconcile succeeds                                  |
| `lastRunTime`              | When the last run finished                                                                                                    |
| `lastRunMode`              | `plan` or `reconcile`                                                                                                         |
| `lastCursor`               | The commit the cursor held after the last run, as `propose` reported it                                                       |
| `lastPR`                   | Number and URL of the bot PR                                                                                                  |
| `lastError`                | The redacted error of the last run, empty after a success                                                                     |
| `lastReconcileTime`        | When the last successful reconcile run, or its last batch, started                                                            |
| `lastReconcileAttemptTime` | When the last reconcile run or batch, successful or not, finished                                                             |
| `reconcileProgress`        | Between [batches](#batches) only: their repos, the `commit` they run at, the page they got to (`after`) and `pagesLeft`       |
| `droppedPages`             | Path, drop reason and token limit the page was over, if any (`maxTokensPerPage`), of the pages runs left as they were         |
| `onboardedTime`            | Set once by [discovery](#the-limit-on-new-repos), when a `Source` it created no longer holds a place                          |

`lastCursor` is informational: every run reads the cursor from `kb-state`. Every run also records a `RunSucceeded` or `RunFailed` event on the `Source`.

`droppedPages` lists the pages `write` dropped, for any [reason](write.md#report), so that a page dropped on every run does not go stale unnoticed. The bot PR body names them too, but a run that changes nothing else opens no PR. Drops alone leave `Ready` `True`. The run's event names up to five of them.

- A run records its drops once `propose` succeeded, even when it fails later. A run that fails before that leaves the list alone, because the next run plans the same pages again.
- A successful reconcile looks at every routed page, so its drops replace the list. One [batch](#batches) looks at part of them, in path order, and replaces only the entries of that part. This is the only way an entry is removed, so with `reconcileInterval: 0s` entries stay until a recovery reconcile or one that a raised token limit starts.
- An `over_budget` entry holds the token limit the page was over. If a `plan` run or a repair drops the page again, for whatever reason, the entry shows the new reason and keeps the lowest limit, because no reconcile has retried the page since. When the `KnowledgeBase`'s `maxTokensPerPage` is higher than that, the next run is a reconcile, whatever `reconcileInterval` says, `0s` included. It starts at least 5 minutes after the last reconcile run. That reconcile replaces the entry with its own result: a page that is still over the limit is recorded with the new one and waits for the schedule. An equal or lower limit starts nothing.
- An entry without a limit starts nothing either, so neither does a page that was only ever dropped for other reasons. Pages dropped before the upgrade to this release wait for the next scheduled reconcile. The field needs the `Source` CRD of this release, see [Install](#install). An older CRD silently removes it, and raising the limit then starts no reconcile.
- A `plan` run sees only its range, so it adds and updates entries and removes none. A later `plan` run that updates a listed page does not make it current: the dropped files stay out of its `routed_paths` until a reconcile sends them. Two dropped changes are never sent after such an update, although a reconcile still removes the entry: any change to a page without `routed_paths`, and the removal of a source file. To refresh such a page, remove its `source_sha`, see [Provenance](write.md#provenance).
- A conflicting page of a bot PR that the [repair](state.md#repairing-a-bot-pr) drops, or leaves out as `over_page_limit`, keeps the default branch's version and is added to the list once the repair is pushed. In a reconcile run, the reconcile's own result for the page replaces it.

Model credentials fail at `credentials` for the writer and at `review` for the reviewer.

Failure stages of a run: `knowledgebase`, `credentials`, `routing`, `declined`, `checkout`, `repair`, `plan`, `reconcile`, `write`, `propose`, `gate`, `review`, `approve`, `dismiss`.

### KnowledgeBase status

Only [discovery](#discovery) writes it. Without `spec.discovery` it is empty.

| Field                    | Meaning                                                                                                          |
| ------------------------ | ---------------------------------------------------------------------------------------------------------------- |
| `conditions[Discovered]` | `True` with the numbers of the last run, or `False` with the redacted error and reason `<Stage>Failed`           |
| `lastDiscoveryTime`      | When the last complete discovery finished                                                                        |
| `matchingRepositories`   | How many repos match, with or without a route                                                                    |
| `onboardingRepositories` | The repos that hold one of the 5 places, see [The limit on new repos](#the-limit-on-new-repos)                   |
| `waitingRepositories`    | How many repos wait for a place                                                                                  |
| `unroutedRepositories`   | The first 20 matching repos that no route covers; the condition's message has their number                       |

A failed run also records a `DiscoveryFailed` event on the `KnowledgeBase`. Its stages are `credentials`, `listing`, `routing`, `pulls`, `delete`, `onboard` and `create`. After a failure in one of the first four, the other fields still show the last complete run.

## Discovery

With `spec.discovery` the controller finds the source repos itself and creates a `Source` for each. A repo opts in on GitHub, with no change to the cluster manifests.

```yaml
spec:
  discovery:
    owner: example-org
    topics: [okf]              # the repo has all of these topics
    properties:                # and all of these custom property values
      knowledge-base: infra
    interval: 1h               # default, at least 1m
```

At least one topic or property is required. Topics are in lower case, as on GitHub. Property names and values are compared exactly, and a property with several values matches when one of them is the wanted value. Archived and disabled repos and the knowledge repo itself never match.

To turn it on:

1. Apply the CRDs of this release by hand, see [Install](#install). An older `KnowledgeBase` CRD silently removes the `discovery` block.
1. Set the chart value `discovery.enabled: true`. Without it the `Discovered` condition is `False` and names the value as soon as a `Source` has to be created or deleted.
1. Add a [`default`](routing.md) to `.kb/routing.yaml`, or an entry for each repo. A repo that no route covers gets no `Source` and is listed in `unroutedRepositories`. Creating a page also needs the template of the route's `type`.
1. Add `spec.discovery`.

Discovery runs at start, when the spec changes and every `interval`. After a failure, or while repos wait for a place, it runs again after 5 minutes if that is sooner. It first reads everything it needs. If the repo listing fails or is incomplete, or the routing map or the open PRs cannot be read, it creates and deletes nothing.

**What it can find.** Only repos the writer App is installed on. A repo with the right topic outside the installation does not show up anywhere.

**Who can opt a repo in.** Any admin of a repo the App is installed on can set a topic. That sends the repo's content, private or not, to the model and puts it into the knowledge repo's PRs, where everyone with access to the knowledge repo can read it. To keep that decision with the organization owners, use a custom property that only they can set, or install the App on selected repos only.

### Created Sources

A created `Source` has the default intervals and an owner reference to its `KnowledgeBase`, so deleting the `KnowledgeBase` deletes it too. Its first run is a reconcile, which writes the repo's pages at once; a hand-written `Source` gets its first pages one `reconcileInterval` after its creation. Its name is made from the `KnowledgeBase`, the repo and a hash. If another object has that name, the condition's message names the repo.

- A hand-written `Source` for the same repo and `KnowledgeBase` wins: discovery creates none, and deletes the one it created.
- Discovery does not change the intervals of an existing `Source`, so you can edit them. A created `Source` whose `repository` or `knowledgeBaseRef` was edited is replaced.
- To take a created `Source` over, remove its owner reference. Discovery then treats it as hand-written.

### When a repo no longer matches

Discovery deletes the created `Source` when its repo loses a topic or property value, is archived, leaves the App installation or is no longer covered by a route. When `spec.discovery` is removed, it deletes all of the `Source`s it created.

Only the `Source` goes. The pages, the cursor on `kb-state` and an open bot PR stay as they are, and nothing updates or repairs that PR any more. If the repo matches again, it gets a new `Source` that starts with a reconcile.

A renamed repo counts as a new one: it gets a new `Source` and, with a `default` route that uses `{repo}`, a new page. The page under the old name stays until you remove it.

### The limit on new repos

Each new repo opens a PR that someone has to review, so at most 5 created `Source`s per `KnowledgeBase` are onboarding at a time. The other repos wait and follow in alphabetical order. The limit is fixed.

A `Source` holds its place from its creation until its first reconcile has succeeded and its bot PR is merged or closed. If that reconcile opens no PR, the place is free at once. Later PRs of the repo take no place. If an update PR is opened before discovery has seen that the first one was merged, the place stays taken until that PR is closed too.

A first reconcile that keeps failing holds its place on purpose. Otherwise an outage of the model endpoint would let all repos through, and their PRs would open together once it is back. If `waitingRepositories` does not go down, look at `onboardingRepositories`: each repo there has either an open bot PR to review, or a `Source` with the error in `lastError`. To skip a broken repo, remove its topic or property.

## Webhooks

Point the writer App's webhook, or a repository webhook on each source repo, at the `<release>-webhook` Service's `/webhook` path through your ingress (`ingress.enabled` renders one), with the secret in the `webhookSecretRef` Secret and the **Push** and **Pull requests** events.

1. Bodies over 5 MiB answer 413.
1. `X-Hub-Signature-256` is checked with HMAC-SHA256, in constant time, against the webhook secret of every `KnowledgeBase`. A missing header or no match answers 401 and queues nothing. Several knowledge bases may share one secret.
1. An event from the knowledge repo of a matching knowledge base, or sent by the writer or review App's bot user, is dropped. The one exception is a person who ticks the [rebuild box](state.md#rebuilding-a-bot-pr-on-request) of an open bot PR: that `pull_request` `edited` event queues the `Source`s of the PR's source repo in that knowledge base.
1. Of all other events, `ping` included, only `push` to the default branch and `pull_request` `closed` with `merged: true` into the default branch queue anything.
1. For those two, the queued `Source`s are those of the event's repository whose knowledge base's secret matched. Anything that queues nothing answers 202.

With a webhook on each source repo instead of the App's, the knowledge repo sends no event. A ticked rebuild box is then read by the next run, at most `requeueInterval` later. Between two [batches](#batches) of a reconcile a tick waits for the next batch, at most 5 minutes, with or without the event.

The bot logins come from `GET /app` and are learned on each knowledge base's first run. The receiver runs on the leader only, and only the leader reports Ready, so the Service sends deliveries to it alone. A stopping leader releases its Lease at once. Keep the Deployment's `Recreate` strategy: under `RollingUpdate` a new Pod would wait for the old Pod's Lease and never become Ready.

## A run

1. Read the writer App Secret and the writer model key, or exchange the writer's [workload identity](#workload-identity) token, so that a wrong rule fails before any repository work.
1. Read `.kb/routing.yaml` from the default branch head, as the README asks CLI users to pass with `--routing`: the bot branch's copy is as old as its PR. If the map has an entry for the repo, its spelling names the bot branch, the cursor and the declined file, even when `spec.repository` has other capitals. If the map does not load, the run dismisses the review App's approvals of any commit but the head of the open bot PR, which it then looks up with the spelling of `spec.repository`, and fails.
1. Record declined bot PRs, see [Operator state](state.md#declined-ranges).
1. Find the open bot PR. If its rebuild box is ticked, rebuild it, see [Rebuilding a bot PR on request](state.md#rebuilding-a-bot-pr-on-request). Otherwise read its `mergeable_state`. A PR that is `behind` is updated with update-branch and a `dirty` one has its conflicting pages regenerated, see [Repairing a bot PR](state.md#repairing-a-bot-pr). Approvals of the review App on any other commit of the PR are dismissed. The checkout commit is the PR's head after the repair, else the default branch head.
1. Download that commit with `GET /repos/{owner}/{repo}/tarball/{sha}` into a temporary directory, removed after the run. The image has no git.
1. `plan`, or `reconcile` while one runs [in batches](#batches), or when `reconcileInterval` has passed since the last successful reconcile run (or since the `Source` was created), or at once for the first one of a `Source` that [discovery](#discovery) created, or when `Ready` has reason `ReconcileRequired`, see [Recovery](#recovery), or when a page was dropped over a token limit that has been raised since, see [Source status](#source-status). After a failed reconcile, at any stage, the next run is a `plan`, and the reconcile is retried after as long as it was overdue when it failed, at least `requeueInterval` and at most 24h: with the default `1h` the waits are 1h, 1h, 2h, 4h, 8h, 16h, then 24h each. A `Source` that was already long overdue waits longer from the first failure. `reconcileInterval: 0s` disables these retries too, except for the first reconcile of a `Source` that discovery created and after a raised token limit. The one after a raised limit counts its waits from when `Reconciled` turned `False`, so if an earlier reconcile had already failed, it waits for that backoff first.
1. `write` against the checkout, then `propose` with the checkout commit as the knowledge base. If the knowledge repo moved meanwhile, the pages are kept or the run is retried soon, see [Serialisation](#serialisation).
1. Only for a `plan` run whose `propose` opened or updated the PR: `gate` without the review. If it passes, read the review App Secret and the reviewer model key (or exchange the reviewer's token), run `review`, `gate` with the review result, and `approve` with the review App.
1. A run whose `propose` pushed nothing, while the bot PR head is still the one the controller last pushed, runs `gate` without the review on that head again, with the plan remembered from that push. It does not review or approve, unless this run's repair moved the head: then, unless it regenerated pages from their provenance or a rebuild kept a page of the old head, it runs the full step above on the repaired head, with the plan of the whole range, so the approval the repair dismissed is given again. If the head moved during the run, or the PR was merged or closed, nothing is gated, reviewed or approved: the controller has no plan for what is there now.

The deterministic gate runs first, so a PR that can never auto-merge costs no reviewer tokens. A reconcile PR always goes to a human, and a run whose `propose` pushed nothing only gates again, apart from the repaired head above. `review` reads GitHub as the writer App: the review App is installed on the knowledge repo only and is used to approve and dismiss.

The pipeline runs in the controller process. A Job per run is the upgrade path when each step needs its own Secrets.

### Batches

A reconcile with more than `maxPages` stale `update` and `create` pages runs in batches, so no run sends more pages to the model than the limit. Each batch takes the next pages in path order, pushes them to the bot PR and records where it stopped in `reconcileProgress`. The next run is the next batch, whatever else is due.

- Every batch reconciles the same source commit. The cursor stays where it is until the last batch, which moves it to that commit after its PR update succeeded. No `plan` runs in between.
- A batch that leaves pages is a successful run: `Ready` is `True` and its message says how many pages are left. `Reconciled` and `lastReconcileTime` change with the last batch only.
- Batches start at least 5 minutes apart, so one `Source` runs at most 12 an hour. A webhook or a restart before that runs nothing. The interval is fixed. A reconcile that a `plan` run [asks for](#recovery) also waits until 5 minutes after the last reconcile run; `plan` runs are not spaced.
- After the last of several batches the next run, a `plan`, follows one second later: it picks up commits merged in the meantime.
- A page a batch drops is not tried again by the later batches of the same reconcile.
- Deletion candidates are listed by the first batch only. If it changes no page, they appear in its log and not in the PR.
- A batch that fails clears `reconcileProgress` and backs off like any failed reconcile, see step 6 of [A run](#a-run). The retry starts at the source HEAD and the first page; pages already on the bot branch are current and are not sent again. This also covers a recorded commit that no longer exists. A missing `KnowledgeBase` is not a failed batch.
- `reconcileProgress` names the source and knowledge repos it belongs to. When `spec.repository`, `spec.knowledgeBaseRef` or the `KnowledgeBase`'s `repository` changes one of them between batches, the next batch starts again at the source HEAD and the first page, still 5 minutes after the previous one.
- The bot PR collects one reconcile section per batch. If it conflicts with the default branch, the [repair](state.md#repairing-a-bot-pr) regenerates the conflicting pages from their provenance and the batches go on.

`reconcileProgress` needs the `Source` CRD of this release, see [Install](#install). An older CRD silently removes it: every batch then starts at the first page, where finished pages are not sent again, but pages that are always dropped are retried each time and can keep the reconcile from getting further, the 5 minutes are not enforced, and `plan` runs can come between batches. The cursor does not pass a left-out page through a batch, but such a `plan` run can move it; the next scheduled reconcile picks the page up by its provenance. Apply the CRDs.

### Recovery

A `plan` run that fails because the cursor diverged from the source history (a force-push or history rewrite), because the range lists 300 or more files or because it affects more than `maxPages` pages can only be continued by `reconcile`. It sets `Ready` to `False` with reason `ReconcileRequired`, and the next run, one second later, is a `reconcile`, whatever `reconcileInterval` says. If the last reconcile run finished less than 5 minutes ago, it waits until then. A successful one is like any other: it re-anchors the cursor, sets `lastReconcileTime`, from which the next scheduled reconcile counts, and the run after it is a `plan`. Its PR goes to a human.

- A recovery that fails is followed by a `plan` run and retried with the backoff of step 6, counted from when `Ready` turned `False`: with the default `requeueInterval` the waits are 1h, 1h, 2h, 4h, 8h, 16h, then 24h each. A webhook meanwhile runs `plan`. If `Ready` was already `False` for another reason, the waits start longer.
- `reconcileInterval: 0s` disables the schedule and the retries of scheduled reconciles, not recovery, which is the only way out of a diverged cursor.
- A source HEAD that is behind the cursor does not start a recovery, because `reconcile` refuses to move the cursor back. The `Source` recovers when its HEAD moves past the cursor again, or diverges from it.
- A diverged range found while [repairing a bot PR](state.md#repairing-a-bot-pr) does not start one either: the repair regenerates the pages from their provenance. A repair that fails starts none, since `reconcile` would go through the same repair first.
- A recovery that selects more than `maxPages` pages runs [in batches](#batches). A page over the token budget is only dropped.

### Serialisation

Each run holds an in-memory lock keyed by the lower-cased knowledge repo. A `Source` whose knowledge repo is busy is queued again after 15 seconds, so two `Source`s of one knowledge repo never run at once, even across two `KnowledgeBase`s naming the same repo. Leader election keeps one active replica, and the cursor compare-and-swap in `propose` still fails a run that loses a race.

The lock does not stop a merge during a run. `propose` then commits the finished pages on top of the new head, if no page of the plan and nothing under `.kb/` changed. This covers merges of other sources' bot PRs, and the merge of the source's own one, after which the pages go into a new PR. Otherwise the run fails with `ProposeFailed`, the cursor stays, and the next run starts from the new head after 30 seconds. The wait doubles with each run in a row that fails this way, up to 1 hour, and is never longer than `requeueInterval`. It starts over after a run that ends in any other way, and after a restart.

A reconcile that fails this way is a failed reconcile: the quick next run is a `plan`, and the reconcile waits for the backoff in step 6 of [A run](#a-run), which bounds what reconciles cost.

### Stale approvals

Every run that pushes nothing gates the unchanged bot PR head again, so a policy or routing change on the base branch is seen without a new commit. When a gate run on head H fails, the controller dismisses, as the review App, every `APPROVED` review the review App posted on H (`PUT /repos/{owner}/{repo}/pulls/{n}/reviews/{id}/dismissals`, covered by **Pull requests** write). Branch protection then stops counting an approval of a head whose latest gate failed, which "Dismiss stale pull request approvals" does not do without a new commit.

Every run with an open bot PR also dismisses the review App's approvals of any commit that is not the PR's current head, right after a repair settles the head and before the new head is checked out, with a message that names the commit. A repair that moved the head and then failed is cleared by the next run. A repaired head is reviewed and approved again, see [Repairing a bot PR](state.md#repairing-a-bot-pr).

A PR whose `mergeable_state` is `dirty` fails the `mergeable` gate rule, so the review App never approves a PR that cannot merge, and its approval of a head that has since gone `dirty` is dismissed the same way.

The plan behind the head is kept in memory: after a restart, a head is gated again only once a run pushes to it.

Publishing the gate result as a required check run was rejected: it needs **Checks** write on the writer App and a check that branch protection must require, next to the approval the review App already posts.

## Workload identity

With [Workload Identity Federation](https://platform.claude.com/docs/en/manage-claude/wif-providers/kubernetes) there is no model API key to store: for a model with a `federation` block the controller asks the Kubernetes API for a token of its own ServiceAccount, exchanges it at `https://api.anthropic.com/v1/oauth/token` for a short-lived access token and calls the model with that. A new ServiceAccount token is requested for every exchange. The access token is cached and replaced shortly before it expires, also in the middle of a run; if that exchange fails, the cached one is used until 30 seconds before it expires. A token the model endpoint refuses with 401 or 403 is dropped, so a corrected rule takes effect with the next run.

**Who can use the identity.** The IDs in a `federation` block are not secret. Once `workloadIdentity.enabled` is on, anyone who can create a `KnowledgeBase` in a watched namespace can use every federation rule that trusts the controller's ServiceAccount, and so spend on its workspace. A Secret reference is limited to its namespace; this is not. Restrict who may write `KnowledgeBase`s, or limit the controller with `--namespace`.

### Claude Console

On the [Workload identity](https://platform.claude.com/keys/workload-identity) page create:

1. A federation issuer for the cluster. Its URL is what this prints:

   ```bash
   kubectl get --raw /.well-known/openid-configuration | jq -r .issuer
   ```

   If that URL is not reachable from the internet, choose the `inline` JWKS source and paste the `keys` array of:

   ```bash
   kubectl get --raw /openid/v1/jwks
   ```

   Anthropic does not refresh inline keys: when the cluster rotates its ServiceAccount signing key, update the issuer by hand, or every exchange fails.

1. A service account, and make it a member of the workspace.
1. A federation rule with `subject_prefix` set to the full `system:serviceaccount:<namespace>:<name>` of the controller's ServiceAccount, with no trailing `*`, `audience` set to `https://api.anthropic.com` (or what the block's `audience` says) and `oauth_scope` `workspace:inference`. With the chart's defaults and a release named `okf-operator` in the namespace `okf-operator`, the subject is `system:serviceaccount:okf-operator:okf-operator`.

The ServiceAccount token lives one hour, the issuer's default maximum.

### Switching from a key

1. Apply the CRDs of this release, see [Install](#install). An older CRD drops the `federation` block.
1. Set `workloadIdentity.enabled: true` and upgrade the release. It adds a Role for `create` on `serviceaccounts/token`, limited to the controller's own ServiceAccount, and the `OKF_POD_NAMESPACE` and `OKF_SERVICE_ACCOUNT` environment variables. Without the chart, add all of them yourself.
1. In the `KnowledgeBase`, set `baseURL` to `https://api.anthropic.com/v1`, add `federation` and remove `apiKeySecretRef`, for the writer, the reviewer or both. A model with both is rejected.
1. After a successful run that called the model, remove the key Secret from the `secrets` value, delete it and revoke the key.

A malformed `ruleID` or `workspaceID` is refused with `400`, and the error names the problem. Every other refusal is `401 Authentication failed`; the reason is in the [authentication history](https://platform.claude.com/keys/workload-identity?tab=history), and a `401` with no entry there usually means an unknown `ruleID`. The CLI takes API keys only. With the [NetworkPolicy](#networkpolicy), the exchange needs the same HTTPS egress as the model endpoint.

## Telemetry

| Metric                            | Type      | Unit | Attributes                                      |
| --------------------------------- | --------- | ---- | ----------------------------------------------- |
| `okf.controller.events.received`  | counter   |      | `okf.controller.event`                          |
| `okf.controller.events.dropped`   | counter   |      | `okf.controller.reason`                         |
| `okf.controller.runs.queued`      | counter   |      | `okf.controller.trigger` (`webhook`, `busy`)    |
| `okf.controller.run.duration`     | histogram | s    | `okf.controller.mode`, `okf.controller.outcome` |
| `okf.controller.run.failures`     | counter   |      | `okf.controller.stage`, `okf.controller.mode`   |
| `okf.controller.merge_to_pr`      | histogram | s    |                                                 |
| `okf.controller.prs.approved`     | counter   |      |                                                 |
| `okf.controller.cursor.staleness` | gauge     | s    | `okf.source.repo`                               |

`propose` adds `okf.propose.prs.repaired` (counter, `{pr}`) for every repair of an open bot PR, with `okf.source.repo` and `okf.propose.repair`: `update_branch` for a behind PR, `regenerate` for a conflicting one and `rebuild` for one whose rebuild box was ticked. It is not part of the per-run `okf.propose.prs.opened` and `okf.propose.prs.updated` counts.

Drop reasons: `signature`, `too_large`, `malformed`, `knowledge_repo`, `bot`, `ignored_event`, `no_source`.

`merge_to_pr` is the time from the earliest source PR merge the webhook saw for a `Source` to the run that opened or updated its knowledge PR and left the cursor at the source HEAD. A batch that leaves pages, or a last batch behind the HEAD, records neither metric. `cursor.staleness` is the time since a run last left the cursor at the source HEAD. Both are kept in memory and start over after a restart, and both are dropped when the `Source` is deleted, so a deleted `Source` stops reporting staleness. `cursor.staleness` carries the source repo only: two `Source`s on the same repo share one series.

Each run is one `controller run` trace with the source, knowledge repo, mode, outcome, PR and, on failure, the stage. Each stage is a child span named after it, carrying the same attributes as the matching CLI command. Each discovery run is one `controller discovery` trace with the knowledge repo, the outcome and `okf.discovery.created` and `okf.discovery.deleted`; once it has read everything also `okf.discovery.matched` and `okf.discovery.waiting`. Each created or deleted `Source` is one log line. Keys, JWTs, installation tokens, webhook secrets, model keys and federation tokens are redacted from logs, events, status and spans.

## Limitations

- GitHub archives honour `export-ignore` and `export-subst`; a knowledge repo that uses them fails `propose`'s checkout check.
- Declined ranges are read from the PR body, so ranges dropped from a very long body are not recorded.
- The pending merge times and bot logins live in memory.

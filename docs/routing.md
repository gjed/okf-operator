# Routing map

The routing map tells `okf-operator` which source repositories feed a knowledge repo, which of their paths matter, and which knowledge pages each path maps to. A changed path that routes nowhere never reaches a later stage.

`plan` reads it from `.kb/routing.yaml` in the knowledge repo checkout given with `--knowledge-dir`. `--routing <file>` reads it from another path.

## Example

```yaml
version: 1
default: # every source repo that has no entry in sources
  bundle: repos
  exclude: ["docs/audits/**", "docs/archive/**"]
  routes:
    - page: repos/{repo}.md
      type: Repository
      paths: ["README.md", "docs/**"]
sources:
  - repo: acme/api
    bundle: product
    exclude: ["**/secrets/**", "**/*.pem"]
    routes:
      - page: product/services/api.md
        paths: ["api/**", "cmd/server/**"]
      - page: product/services/billing.md
        type: Service
        paths: ["billing/**"]
```

A complete file is in [`examples/routing.yaml`](../examples/routing.yaml).

## Schema

| Key                        | Required | Description                                                                          |
| -------------------------- | -------- | ------------------------------------------------------------------------------------ |
| `version`                  | yes      | Must be `1`. Any other value fails loading.                                          |
| `default`                  | no       | [Entry](#default-entry) for every source repo that has none in `sources`.            |
| `sources[].repo`           | yes      | Source repo as `owner/name`. Each repo appears at most once, compared ignoring case. |
| `sources[].bundle`         | yes      | Bundle directory in the knowledge repo that this source writes to.                   |
| `sources[].exclude`        | no       | Globs for paths that never route, even when a route matches them.                    |
| `sources[].routes[].page`  | yes      | Target page: a relative `.md` path inside the bundle directory.                      |
| `sources[].routes[].type`  | no       | Concept type. When set, the page may be created if it does not exist.                |
| `sources[].routes[].paths` | yes      | Globs for source paths that route to the page. At least one.                         |

Unknown keys fail loading, so a typo cannot silently disable a route.

## Default entry

`default` takes the keys of a source entry except `repo`. It covers every source repo that has no entry in `sources`. An entry in `sources` replaces the default completely: nothing is merged, not even `exclude`.

**Upgrade first.** Older builds refuse a map with `default` as an unknown key, and then every source fails. Upgrade the controller, and the CLI where you use it, before you add the key.

Two placeholders work in `page`, and only there:

| Placeholder | Stands for                      | `Acme/API` gives |
| ----------- | ------------------------------- | ---------------- |
| `{repo}`    | Name of the repo, in lower case | `api`            |
| `{owner}`   | Its owner, in lower case        | `acme`           |

Every page needs `{repo}`. If your source repos have several owners, use both, as in `repos/{owner}/{repo}.md`. Otherwise two repos of the same name write to the same page.

A placeholder must fill a whole path segment, apart from the `.md` at the end: `repos/{repo}.md` and `repos/{repo}/api.md` load, `repos/{repo}-api.md` and `repos/{owner}-{repo}.md` do not. Next to other text, two repos could get the same page: with `repos/{repo}.md` and `repos/{repo}-api.md`, both `acme/web` and `acme/web-api` would write to `repos/web-api.md`.

With several routes, start every page with the same segments, such as `repos/{owner}/{repo}/`. Loading does not check this: with `repos/{repo}/api.md` and `repos/{owner}/{repo}.md`, both `acme/api` and `other/acme` write to `repos/acme/api.md`.

Before you add a default:

- It also starts to fill pages for the `Source`s you wrote by hand that have no entry yet.
- Creating a page needs the template `.kb/templates/<type>.md` for the route's `type`. Without it the page is dropped. See [Knowledge repo config](write.md#knowledge-repo-config).
- `docs/**` can be more than `maxTokensPerPage` allows, and the page is then dropped. Use `exclude` to keep old audits and migration notes out. See [Budget](write.md#budget).

### Repos the default does not cover

A repo is not covered when one of its pages would be named `index.md` or `log.md`, be in a `.kb` directory, or not be a valid page of the bundle. With `repos/{repo}.md`, that is a repo called `index` or `log`. It is handled like any [source not in the map](#sources-not-in-the-map) until you give it an entry in `sources`. A page such as `repos/{repo}/index.md` is reserved for every repo, so that default covers none.

### Moving a repo to its own entry

When you later add an entry for a repo, the page the default created stays where it is. Remove it, or move it to the new page, by hand. Write `repo` in the same case as in the `Source`: the cursor is stored under that name, and a repo without a cursor starts again at its current HEAD.

## Validation

The file is validated when it is loaded, and every problem is reported in one error. Loading fails when:

- `version` is not `1`
- a key is unknown
- a repo is not `owner/name`, or appears twice
- a bundle is empty, absolute or contains `..`
- a target page is absolute, contains a `..` segment, is not a clean path (`./`, `//`), does not end in `.md`, or is outside its source's bundle
- two routes of one source give the same page different `type` values
- a route has no paths
- a glob in `paths` or `exclude` is invalid

These rules hold for `default` too. Loading also fails when:

- `default` has no routes, or one of its routes has no `type`
- the bundle of `default` contains a `{` or `}`
- a page in `default` does not contain `{repo}`
- a page in `default` contains a `{` or `}` that is not part of `{repo}` or `{owner}`
- a placeholder in a page of `default` shares its path segment with other text, apart from the `.md` at the end

A routing map that fails to load makes `plan` exit 1.

## Matching

Globs use [doublestar](https://github.com/bmatcuk/doublestar) syntax and match repo-relative paths with `/` separators. Matching is case-sensitive.

- `*` matches within one path segment, `**` matches any number of segments: `deploy/**/*.yaml` matches `deploy/prod/app/values.yaml`.
- A path that matches an `exclude` glob is reported as excluded and routes nowhere.
- A path that matches no route is reported as unrouted and logged once at info level.
- A path that matches several routes routes to every matched page. Each page appears once in the plan with all the paths that routed to it.
- A renamed file routes by both its previous and its new path.

## Page state

`plan` checks each target page in the knowledge checkout:

| Page exists | Route has `type` | State     |
| ----------- | ---------------- | --------- |
| yes         | either           | `update`  |
| no          | yes              | `create`  |
| no          | no               | `missing` |

Later stages never create a `missing` page.

## Sources not in the map

A source repo with no entry uses the [default entry](#default-entry). When the map has none, or it does not cover the repo, `plan` succeeds with an empty plan and logs `source not onboarded`, and `reconcile` exits 1.

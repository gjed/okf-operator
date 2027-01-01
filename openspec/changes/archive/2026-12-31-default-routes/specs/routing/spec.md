# Spec Delta

## ADDED Requirements

### Requirement: Default entry

The routing map MAY hold one `default` entry with the keys of a source entry except `repo`. It SHALL apply to every source repo that has no entry in `sources`, compared ignoring case. An entry in `sources` SHALL replace the default completely. In a default page, `{repo}` SHALL stand for the repo's name and `{owner}` for its owner, both in lower case.

#### Scenario: Repo without an entry

- **WHEN** the default has bundle `repos` and page `repos/{repo}.md`, and `Acme/Web` has no entry
- **THEN** `Acme/Web` is bound to bundle `repos` and its page is `repos/web.md`

#### Scenario: Repo with an entry

- **WHEN** `acme/api` has an entry without `exclude` and the default has one
- **THEN** only the entry's bundle and routes apply to `acme/api`, and nothing is excluded

#### Scenario: Owner in the page

- **WHEN** the default page is `repos/{owner}/{repo}.md`
- **THEN** `acme/web` gets `repos/acme/web.md` and `other/web` gets `repos/other/web.md`

#### Scenario: No default

- **WHEN** the map has no `default` and a repo has no entry
- **THEN** the repo is not onboarded

### Requirement: Default entry validation

The default SHALL follow the rules for the bundle, globs, paths, target pages and types of a source entry. It SHALL have at least one route, every route SHALL have a `type`, and every page SHALL contain `{repo}`. Any `{` or `}` in a page that is not part of `{repo}` or `{owner}` SHALL be an error that names both placeholders. A `{` or `}` in the bundle SHALL be an error. A violation SHALL fail loading, reported together with all others.

#### Scenario: Page without the repo

- **WHEN** a default page is `repos/all.md`
- **THEN** loading fails and the error names the page and `{repo}`

#### Scenario: Unknown placeholder

- **WHEN** a default page is `repos/{repo}-{name}.md`
- **THEN** loading fails and the error names `{repo}` and `{owner}`

#### Scenario: Placeholder in the bundle

- **WHEN** the default has bundle `{repo}` and page `{repo}/readme.md`
- **THEN** loading fails and the error names the bundle

#### Scenario: Route without type

- **WHEN** a default route has no `type`
- **THEN** loading fails

#### Scenario: Repo key

- **WHEN** the default has the key `repo`
- **THEN** loading fails and the error names the key

### Requirement: Placeholders fill a whole path segment

In a default page, `{repo}` and `{owner}` SHALL each fill a whole path segment, leaving out the `.md` extension of the page. A placeholder next to other text SHALL fail loading.

#### Scenario: Placeholder next to other text

- **WHEN** the default has the pages `repos/{repo}.md` and `repos/{repo}-api.md`, so that `acme/web` and `acme/web-api` would share `repos/web-api.md`
- **THEN** loading fails and the error names `repos/{repo}-api.md`

#### Scenario: Two placeholders in one segment

- **WHEN** a default page is `repos/{owner}-{repo}.md`
- **THEN** loading fails

#### Scenario: Whole segments

- **WHEN** the default has the pages `repos/{owner}/{repo}.md` and `repos/{owner}/{repo}/api.md`
- **THEN** loading succeeds

### Requirement: Repos the default does not cover

A repo SHALL NOT be covered by the default when, with the placeholders filled in, one of its pages is named `index.md` or `log.md`, is in a `.kb` directory, or is not a valid target page of the bundle. Such a repo SHALL be treated as not onboarded unless it has an entry in `sources`.

#### Scenario: Repo named like a reserved file

- **WHEN** the default page is `repos/{repo}.md` and `acme/index` has no entry
- **THEN** `acme/index` is not onboarded, and other repos are still covered

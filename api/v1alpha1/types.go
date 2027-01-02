package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Keys every referenced Secret holds. Secrets are referenced by name only.
const (
	// SecretKeyAppID and SecretKeyPrivateKey are a GitHub App's ID and PEM key.
	SecretKeyAppID      = "app-id"
	SecretKeyPrivateKey = "private-key"
	// SecretKeyAPIKey is a model API key.
	SecretKeyAPIKey = "api-key"
	// SecretKeyWebhook is the GitHub webhook secret.
	SecretKeyWebhook = "secret"
)

// SecretRef names a Secret in the referring object's namespace.
type SecretRef struct {
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
}

// DefaultAudience is the audience of the ServiceAccount token a federation
// block exchanges when it names none.
const DefaultAudience = "https://api.anthropic.com"

// Federation authenticates to the Claude API with Workload Identity
// Federation: the controller exchanges a token of its own ServiceAccount for a
// short-lived access token. No field is secret.
type Federation struct {
	// RuleID is the federation rule, fdrl_...
	// +kubebuilder:validation:MinLength=1
	RuleID string `json:"ruleID"`
	// OrganizationID is the Anthropic organization's UUID.
	// +kubebuilder:validation:MinLength=1
	OrganizationID string `json:"organizationID"`
	// ServiceAccountID is the rule's Anthropic service account, svac_...
	// +optional
	ServiceAccountID string `json:"serviceAccountID,omitempty"`
	// WorkspaceID is the workspace of the token, wrkspc_..., needed when the
	// rule covers more than one.
	// +optional
	WorkspaceID string `json:"workspaceID,omitempty"`
	// Audience is the audience of the ServiceAccount token, the one the rule
	// matches.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:default="https://api.anthropic.com"
	// +optional
	Audience string `json:"audience,omitempty"`
}

// Model is an OpenAI-compatible model endpoint.
// +kubebuilder:validation:XValidation:rule="!(has(self.apiKeySecretRef) && has(self.federation))",message="apiKeySecretRef and federation are mutually exclusive"
// +kubebuilder:validation:XValidation:rule="!has(self.federation) || (isURL(self.baseURL) && url(self.baseURL).getScheme() == 'https' && url(self.baseURL).getHost() in ['api.anthropic.com', 'api.anthropic.com:443'])",message="baseURL must be on https://api.anthropic.com when federation is set"
type Model struct {
	// BaseURL is the API base URL, e.g. http://ollama:11434/v1.
	// +kubebuilder:validation:MinLength=1
	BaseURL string `json:"baseURL"`
	// Name is the model name.
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
	// APIKeySecretRef names a Secret whose api-key is the model API key.
	// +optional
	APIKeySecretRef *SecretRef `json:"apiKeySecretRef,omitempty"`
	// Federation authenticates with Workload Identity Federation instead of
	// an API key.
	// +optional
	Federation *Federation `json:"federation,omitempty"`
}

// Identity is a GitHub App and the model it drives.
type Identity struct {
	// AppSecretRef names a Secret holding the App's app-id and private-key.
	AppSecretRef SecretRef `json:"appSecretRef"`
	// Model is the model this identity uses.
	Model Model `json:"model"`
}

// Limits bound one write and review run. An unset field takes its default.
type Limits struct {
	// MaxPages is the most update and create pages in one run.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:default=10
	// +optional
	MaxPages int32 `json:"maxPages,omitempty"`
	// MaxTokensPerPage is the most model tokens for one page, for write and
	// for review.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:default=16000
	// +optional
	MaxTokensPerPage int32 `json:"maxTokensPerPage,omitempty"`
}

// KnowledgeBaseSpec is a knowledge repository and the credentials that write
// and review it.
type KnowledgeBaseSpec struct {
	// Repository is the knowledge repo, owner/name.
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9._-]+$`
	Repository string `json:"repository"`
	// Writer is the App that plans, writes and proposes, and the writer model.
	Writer Identity `json:"writer"`
	// Reviewer is the review-only App that approves, and the reviewer model.
	Reviewer Identity `json:"reviewer"`
	// WebhookSecretRef names a Secret whose secret verifies GitHub webhooks.
	WebhookSecretRef SecretRef `json:"webhookSecretRef"`
	// Limits bound the model work of one run.
	// +optional
	Limits *Limits `json:"limits,omitempty"`
	// Discovery creates a Source for each matching repo the writer App is
	// installed on. It needs the chart value discovery.enabled.
	// +optional
	Discovery *Discovery `json:"discovery,omitempty"`
}

// Discovery selects the repos that get a Source. A repo matches when it has all
// of the topics and all of the property values.
// +kubebuilder:validation:XValidation:rule="(has(self.topics) && size(self.topics) > 0) || (has(self.properties) && size(self.properties) > 0)",message="at least one topic or property is required"
type Discovery struct {
	// Owner is the organization or user whose repos are searched.
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9][A-Za-z0-9-]*$`
	Owner string `json:"owner"`
	// Topics are the GitHub topics a repo must have, in lower case.
	// +kubebuilder:validation:items:Pattern=`^[a-z0-9][a-z0-9-]*$`
	// +listType=set
	// +optional
	Topics []string `json:"topics,omitempty"`
	// Properties are the custom property values a repo must have, compared
	// exactly. A property with several values matches when one is the value.
	// +optional
	Properties map[string]string `json:"properties,omitempty"`
	// Interval is the time between two runs.
	// +kubebuilder:default="1h"
	// +kubebuilder:validation:XValidation:rule="duration(self) >= duration('1m')",message="interval must be at least 1m"
	// +optional
	Interval *metav1.Duration `json:"interval,omitempty"`
}

// ConditionDiscovered is the result of the last discovery run.
const ConditionDiscovered = "Discovered"

// KnowledgeBaseStatus is the result of discovery, empty without it. A run that
// fails before it changes anything only updates the condition.
type KnowledgeBaseStatus struct {
	// +optional
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
	// LastDiscoveryTime is when the last complete discovery finished.
	// +optional
	LastDiscoveryTime *metav1.Time `json:"lastDiscoveryTime,omitempty"`
	// MatchingRepositories counts the repos that match, with or without a route.
	// +optional
	MatchingRepositories int32 `json:"matchingRepositories,omitempty"`
	// OnboardingRepositories are the repos whose created Source holds one of
	// the places for onboarding.
	// +optional
	OnboardingRepositories []string `json:"onboardingRepositories,omitempty"`
	// WaitingRepositories counts the repos that wait for such a place.
	// +optional
	WaitingRepositories int32 `json:"waitingRepositories,omitempty"`
	// UnroutedRepositories are the first matching repos, in alphabetical order,
	// that no route covers. The condition's message has their number.
	// +optional
	UnroutedRepositories []string `json:"unroutedRepositories,omitempty"`
}

// KnowledgeBase is one knowledge repository kept in sync by the controller.
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=kb
// +kubebuilder:printcolumn:name="Repository",type=string,JSONPath=`.spec.repository`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type KnowledgeBase struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   KnowledgeBaseSpec   `json:"spec"`
	Status KnowledgeBaseStatus `json:"status,omitempty"`
}

// KnowledgeBaseList is a list of KnowledgeBase.
// +kubebuilder:object:root=true
type KnowledgeBaseList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []KnowledgeBase `json:"items"`
}

// KnowledgeBaseRef names a KnowledgeBase in the referring object's namespace.
type KnowledgeBaseRef struct {
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
}

// SourceSpec is one source repository feeding a knowledge base.
type SourceSpec struct {
	// Repository is the source repo, owner/name.
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9._-]+$`
	Repository string `json:"repository"`
	// KnowledgeBaseRef names the KnowledgeBase this source feeds.
	KnowledgeBaseRef KnowledgeBaseRef `json:"knowledgeBaseRef"`
	// RequeueInterval is the longest time between two runs without a webhook.
	// +kubebuilder:default="1h"
	// +optional
	RequeueInterval *metav1.Duration `json:"requeueInterval,omitempty"`
	// ReconcileInterval is the time between two reconcile runs, weekly by
	// default. 0s disables the schedule; a plan run that requires a
	// reconcile still starts one, and a Source that discovery created still
	// gets its first one.
	// +kubebuilder:default="168h"
	// +optional
	ReconcileInterval *metav1.Duration `json:"reconcileInterval,omitempty"`
}

// PullRequest identifies a knowledge PR.
type PullRequest struct {
	Number int    `json:"number"`
	URL    string `json:"url,omitempty"`
}

// Run modes.
const (
	ModePlan      = "plan"
	ModeReconcile = "reconcile"
)

const (
	// ConditionReady is True after a successful run and False after a failed one.
	ConditionReady = "Ready"
	// ConditionReconciled is the result of the last reconcile run; plan runs
	// leave it unchanged.
	ConditionReconciled = "Reconciled"
)

// DroppedPage is a page a run left as it was.
type DroppedPage struct {
	// Path is the page in the knowledge repo.
	Path string `json:"path"`
	// Reason is the drop reason of the write report, or over_page_limit for a
	// page a bot PR repair left out.
	Reason string `json:"reason"`
	// MaxTokensPerPage is the lowest token limit the page was over since a
	// reconcile last looked at it. A later drop for another reason keeps it. A
	// higher limit in the KnowledgeBase makes a reconcile due.
	// +optional
	MaxTokensPerPage int32 `json:"maxTokensPerPage,omitempty"`
}

// ReconcileProgress is where a reconcile that runs in batches stands.
type ReconcileProgress struct {
	// Repository and KnowledgeRepository are the source and knowledge repos
	// the batches run for. A reconcile whose repos changed starts again.
	Repository          string `json:"repository"`
	KnowledgeRepository string `json:"knowledgeRepository"`
	// Commit is the source commit every batch reconciles at.
	Commit string `json:"commit"`
	// After is the last page path the batches handled.
	After string `json:"after"`
	// PagesLeft counts the pages left for later batches.
	PagesLeft int32 `json:"pagesLeft"`
}

// SourceStatus is what the last runs did. The cursor itself lives on the
// knowledge repo's kb-state branch; LastCursor is informational.
type SourceStatus struct {
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	// +optional
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
	// LastRunTime is when the last run finished.
	// +optional
	LastRunTime *metav1.Time `json:"lastRunTime,omitempty"`
	// LastRunMode is plan or reconcile.
	// +optional
	LastRunMode string `json:"lastRunMode,omitempty"`
	// LastCursor is the commit the cursor held after the last successful run.
	// Runs never read it: the cursor on kb-state is the source of truth.
	// +optional
	LastCursor string `json:"lastCursor,omitempty"`
	// LastPR is the knowledge PR the last successful run opened or updated.
	// +optional
	LastPR *PullRequest `json:"lastPR,omitempty"`
	// LastError is the redacted error of the last run, empty after a success.
	// +optional
	LastError string `json:"lastError,omitempty"`
	// LastReconcileTime is when the last successful reconcile run finished.
	// +optional
	LastReconcileTime *metav1.Time `json:"lastReconcileTime,omitempty"`
	// LastReconcileAttemptTime is when the last reconcile run, successful or
	// not, finished. The retry of a failed one is counted from it.
	// +optional
	LastReconcileAttemptTime *metav1.Time `json:"lastReconcileAttemptTime,omitempty"`
	// ReconcileProgress is set between the batches of a reconcile over the
	// page limit; the next run is the next batch.
	// +optional
	ReconcileProgress *ReconcileProgress `json:"reconcileProgress,omitempty"`
	// OnboardedTime is when discovery found the first reconcile of a Source it
	// created done and its bot branch without an open PR. Until then the Source
	// holds one of the places for onboarding.
	// +optional
	OnboardedTime *metav1.Time `json:"onboardedTime,omitempty"`
	// DroppedPages are the pages runs dropped. A successful reconcile run
	// replaces the entries of the pages it looked at; other runs only add and
	// update entries.
	// +optional
	// +listType=map
	// +listMapKey=path
	DroppedPages []DroppedPage `json:"droppedPages,omitempty"`
}

// Source is one source repository the controller keeps a knowledge base in
// sync with.
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=okfsrc
// +kubebuilder:printcolumn:name="Repository",type=string,JSONPath=`.spec.repository`
// +kubebuilder:printcolumn:name="KnowledgeBase",type=string,JSONPath=`.spec.knowledgeBaseRef.name`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Cursor",type=string,JSONPath=`.status.lastCursor`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type Source struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   SourceSpec   `json:"spec"`
	Status SourceStatus `json:"status,omitempty"`
}

// SourceList is a list of Source.
// +kubebuilder:object:root=true
type SourceList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Source `json:"items"`
}

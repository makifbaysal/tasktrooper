import { apiUrl } from "@/lib/apiBase";
import { getApiToken } from "@/lib/auth";
import { deviceLang } from "@/lib/languages";
import { createChatStreamDecoder, type ChatStreamEvent } from "@/lib/sse";

export interface ToolPolicy {
  allow_mcp_servers?: string[];
  allow_tools?: string[];
}

export interface Session {
  id: string;
  title: string;
  model: string;
  workspace_dir?: string;
  project_id?: string;
  agent_id?: string;
  created_at: string;
  updated_at: string;
  expires_at?: string;
}

export type TaskColumn = string;

export interface BoardSettings {
  key_prefix: string;
}

export interface BoardColumn {
  id: string;
  slug: string;
  label: string;
  position: number;
  is_backlog: boolean;
}

export interface BoardMember {
  agent_id: string;
}

export interface BoardSubscription {
  agent_id: string;
  column_slug: string;
}

export interface BoardTransition {
  from: string;
  to: string;
}

export interface WorkspaceConfig {
  settings: BoardSettings;
  columns: BoardColumn[];
  members: BoardMember[];
  subscriptions: BoardSubscription[];
  transitions: BoardTransition[];
  /** The recommended rules for the stock columns; "Reset to defaults" applies them. */
  default_transitions?: BoardTransition[];
}

/** A column subscription may also filter which task types wake the agent; null = every type. */
export interface AgentColumnSubscription {
  column_slug: string;
  task_types: string[] | null;
}

export interface AgentSubscriptionsResponse {
  column_slugs: string[];
  subscriptions: AgentColumnSubscription[];
}

/** Per-agent prompt handed to the agent when a task arrives in a column. */
export interface AgentColumnInstruction {
  column_slug: string;
  instruction: string;
}

export type RoleArea = string;

/** Well-known repo areas offered as presets; any other string is a valid area too. */
export const ROLE_AREAS: RoleArea[] = ["backend", "frontend", "mobile", "data", "game"];

/** One behaviour attached to a task type or a workflow stage; params keyed by BehaviourSpec.params[].name. */
export interface BehaviourRef {
  key: string;
  params?: Record<string, string>;
}

export interface RoleAssignment {
  agent_id: string;
  /** Read-only, filled by the server for display. */
  agent_name?: string;
  /** null = any area. */
  areas: RoleArea[] | null;
  priority: number;
}

export interface Role {
  id: string;
  key: string;
  name: string;
  description: string;
  required_tools: string[];
  assignments: RoleAssignment[];
  /** Purpose keys (system_task_assignee, repo_profiler) currently pointed at this role. */
  purposes: string[];
}

export interface CreateRoleInput {
  key: string;
  name: string;
  description?: string;
  required_tools?: string[];
}

export interface UpdateRoleInput {
  name: string;
  description?: string;
  required_tools?: string[];
}

export interface SetRoleAssignmentsInput {
  assignments: { agent_id: string; areas: RoleArea[] | null; priority: number }[];
  confirm_grant_tools?: boolean;
}

// 422 (missing_tools, saved:false) is a normal outcome here, not an error —
// the caller opens a confirm-and-grant dialog. Mirrors AnalizAssignmentResult's
// old shape, generalized to any role.
export interface RoleAssignmentsResult {
  saved: boolean;
  role?: Role;
  granted_tools?: Record<string, string[]>;
  missing_tools?: Record<string, string[]>;
}

export interface AgentRoleRef {
  role_id: string;
  key: string;
  name: string;
  areas: RoleArea[] | null;
}

export interface SetAgentRolesInput {
  roles: { role_id: string; areas: RoleArea[] | null }[];
  confirm_grant_tools?: boolean;
}

export interface AgentRolesResult {
  saved: boolean;
  roles?: AgentRoleRef[];
  granted_tools?: Record<string, string[]>;
  missing_tools?: Record<string, string[]>;
}

/** Hook names, not roles: which role currently answers a system-created task / repo profile run. */
export type RolePurposeKey = "system_task_assignee" | "repo_profiler";

export const ROLE_PURPOSE_KEYS: RolePurposeKey[] = ["system_task_assignee", "repo_profiler"];

export interface RolePurposeAssignment {
  purpose: RolePurposeKey;
  role_id: string | null;
}

export type AssigneeMode = "none" | "default" | "override";

export interface TaskTypeDef {
  key: string;
  label: string;
  key_prefix: string;
  position: number;
  is_default: boolean;
  is_defect: boolean;
  assignee_role_id?: string | null;
  assignee_mode: AssigneeMode;
  behaviours: BehaviourRef[];
  built_in: boolean;
  task_count: number;
}

export interface CreateTaskTypeInput {
  key: string;
  label: string;
  key_prefix: string;
  /** Copies label/prefix/behaviours/stages from an existing type as a starting point. */
  clone_from?: string;
}

export interface UpdateTaskTypeInput {
  label: string;
  key_prefix: string;
  position: number;
  is_default: boolean;
  is_defect: boolean;
  assignee_role_id?: string | null;
  assignee_mode: AssigneeMode;
  behaviours: BehaviourRef[];
}

export type StageKind =
  | "intake"
  | "queue"
  | "work"
  | "review"
  | "approval"
  | "rework"
  | "parked"
  | "terminal";

export const STAGE_KINDS: StageKind[] = [
  "intake",
  "queue",
  "work",
  "review",
  "approval",
  "rework",
  "parked",
  "terminal",
];

export type StageParticipantMode = "worker" | "approver";

export interface StageParticipant {
  role_id: string;
  mode: StageParticipantMode;
  instructions: string;
  position: number;
}

export interface WorkflowStage {
  id?: string;
  column_slug: string;
  position: number;
  on_path: boolean;
  kind: StageKind;
  behaviours: BehaviourRef[];
  instructions: string;
  participants: StageParticipant[];
}

export interface TaskTypeWorkflow {
  task_type: string;
  stages: WorkflowStage[];
}

export interface WorkflowProblem {
  column_slug: string;
  field: string;
  message: string;
}

// 422 with `problems` is a normal outcome (inline per-stage/field errors), not
// a thrown error.
export interface UpdateWorkflowResult {
  saved: boolean;
  stages?: WorkflowStage[];
  error?: string;
  problems?: WorkflowProblem[];
}

export type BehaviourParamType = "column" | "string" | "enum" | "bool";

export interface BehaviourParamSpec {
  name: string;
  type: BehaviourParamType;
  options?: string[];
  required: boolean;
}

export type BehaviourScope = "stage" | "type";

// When a stage-scoped behaviour's effect fires — a presentation grouping for
// the Settings UI, not a new firing rule; every behaviour already fires at
// its own fixed point in the engine. A type-scoped behaviour has no
// meaningful entry/exit and is always "other".
export type BehaviourGroup = "entry" | "exit" | "other";

export interface BehaviourSpec {
  key: string;
  scope: BehaviourScope;
  group: BehaviourGroup;
  /** Stage kinds this behaviour can fire on; empty means every kind. */
  kinds: StageKind[];
  label: string;
  description: string;
  params: BehaviourParamSpec[];
}

export interface WorkflowBehavioursResponse {
  behaviours: BehaviourSpec[];
  kinds: StageKind[];
  areas: RoleArea[];
}

export interface ActivityItem {
  id: string;
  kind: "board_event" | "agent_run" | "chat_message";
  project_id?: string;
  task_id?: string;
  agent_id?: string;
  session_id?: string;
  status?: string;
  summary?: string;
  event_type?: string;
  payload?: Record<string, unknown>;
  created_at: string;
}

export interface TaskComment {
  id: string;
  task_id: string;
  author_type: string;
  author_id: string;
  author_name?: string;
  content: string;
  created_at: string;
  attachments?: AttachmentMeta[];
}

export type LocalPreviewStatus = "starting" | "running" | "stopped" | "failed";

/** One task's "run it locally" process — see localpreview.Service. */
export interface LocalPreview {
  repository_id: string;
  task_id: string;
  branch: string;
  command: string;
  status: LocalPreviewStatus;
  url?: string;
  detail?: string;
  started_at: string;
  log_tail?: string[];
}

export interface TaskAgentRun {
  id: string;
  task_id: string;
  agent_id: string;
  board_event_id: string;
  session_run_id?: string;
  status: string;
  summary: string;
  /** Token spend summed over every LLM call the run made. prompt_tokens is the
   * TOTAL prompt size; the cache counters are subsets of it. Optional so a
   * frontend deployed ahead of the server reads them as absent, not NaN. */
  llm_calls?: number;
  prompt_tokens?: number;
  completion_tokens?: number;
  cache_read_tokens?: number;
  cache_write_tokens?: number;
  created_at: string;
  updated_at: string;
}

export type RunTraceCategory = "read" | "change" | "exec" | "external" | "board" | "undo";

/** One tool call of a board run, recorded when the call finished. `detail`
 * holds the structured summary of its arguments and outcome (paths, line
 * ranges, hashes, command, exit code, output edges); never file contents. */
export interface RunTraceEvent {
  run_id: string;
  seq: number;
  at: string;
  duration_ms: number;
  tool: string;
  native_tool?: string;
  source: string;
  category: RunTraceCategory;
  target?: string;
  status: "ok" | "error" | "unfinished";
  error?: string;
  detail?: Record<string, unknown>;
}

export interface RunTraceFileChange {
  path: string;
  status: string;
  from?: string;
}

export interface RunTraceVerification {
  computed_at: string;
  base_sha: string;
  head_sha?: string;
  available: boolean;
  reason?: "no_checkout" | "no_base" | "git_failed" | string;
  files: RunTraceFileChange[];
  unrecorded: string[];
  recorded_only: string[];
  tracked_files: number;
  untouched: number;
}

export interface RunTraceCounts {
  read: number;
  change: number;
  exec: number;
  external: number;
  board: number;
  undo: number;
  failed: number;
  total: number;
  read_files: number;
  changed_files: number;
}

export interface RunTraceEffect {
  seq: number;
  tool: string;
  kind: string;
  target?: string;
}

export interface RunTraceSummary {
  run: {
    run_id: string;
    base_sha?: string;
    head_sha?: string;
    branch?: string;
    column_before?: string;
    remote?: boolean;
    events: number;
    dropped: number;
    started_at: string;
    finished_at?: string;
  };
  counts: RunTraceCounts;
  verification?: RunTraceVerification;
  non_undoable: RunTraceEffect[];
}

export interface RunUndoPreview {
  run_id: string;
  supported: boolean;
  reason?: string;
  mode: "reset" | "revert" | "nothing";
  branch?: string;
  base_sha?: string;
  head_sha?: string;
  commits: { sha: string; subject: string }[];
  files: RunTraceFileChange[];
  uncommitted: RunTraceFileChange[];
  pushed: boolean;
  remote_branch_sha?: string;
  remote_ahead: boolean;
  pull_request?: { url: string; number?: number; merged: boolean; merge_sha?: string };
  release?: {
    id: string;
    version: string;
    status: string;
    rollback_allowed: boolean;
    rollback_refusal?: string;
    proposed: boolean;
  };
  backup_ref: string;
  non_undoable: RunTraceEffect[];
  move_to?: string;
  revert_available: boolean;
}

export interface RunUndoResult {
  run_id: string;
  mode: string;
  backup_ref: string;
  reset_to?: string;
  push_pending: boolean;
  force_pushed: boolean;
  cleaned_paths: string[];
  left_untracked: string[];
  moved_to?: string;
  stale_criteria: number;
  non_undoable: RunTraceEffect[];
}

export interface RunRollbackProposalResult {
  run_id: string;
  release_id: string;
  version: string;
}

export interface RunRevertResult {
  run_id: string;
  branch: string;
  pr_url?: string;
  pr_error?: string;
  merge_sha: string;
}

/** One board event in a task's history (created / moved / assigned / commented). */
export interface TaskEvent {
  id: string;
  repository_id: string;
  task_id: string;
  event_type: string;
  payload?: Record<string, unknown>;
  created_at: string;
}

export interface TaskPipelineJob {
  id: string;
  pipeline_id: string;
  name: string;
  command: string;
  status: "pending" | "running" | "success" | "failed" | "skipped";
  exit_code?: number;
  output?: string;
  duration_ms: number;
  position: number;
  run_url?: string;
  coverage_pct?: number;
}

// PipelineGateReason is why the code-review gate let a reviewer through with no
// green build behind it. It is a closed set on the server
// (domain.PipelineGateReason*), and the UI must render a sentence for each:
//
//   timeout          — nothing reported inside the gate window
//   ci_unavailable   — GitHub refused to run (quota/billing) or no run exists
//   no_ci_configured — this repository has no build/test job mapped
//   gate_disabled    — history only: the pipeline gate can no longer be
//                       disabled, so only events recorded before it became
//                       unconditional carry this reason
export type PipelineGateReason = "timeout" | "ci_unavailable" | "no_ci_configured" | "gate_disabled";

export interface TaskPipeline {
  id: string;
  task_id: string;
  repository_id: string;
  trigger: "ready_for_qa" | "manual" | "retry" | "stage_deploy" | "preprod_deploy" | "prod_deploy";
  // "skipped": nothing ran (no job/workflow mapped). It passes the gate like a
  // success but proves nothing, so it must never render as green.
  status: "pending" | "running" | "success" | "failed" | "skipped";
  provider?: "github_actions" | "none" | "";
  note?: string;
  // gate_reason is why the code-review gate opened WITHOUT a green build: the
  // board stopped waiting (timeout), GitHub said the run could not happen
  // (ci_unavailable), or nothing was configured to run (no_ci_configured).
  // Empty on every ordinary pipeline.
  gate_reason?: PipelineGateReason;
  created_at: string;
  started_at?: string;
  finished_at?: string;
  jobs?: TaskPipelineJob[];
  coverage_pct?: number;
}

/**
 * A restore fetches a registered repository's code from its recorded remote
 * onto this machine — the case where the workspace moved and every recorded
 * folder is on the old one.
 *
 * A clone is minutes long, so the request that starts it returns immediately
 * and this is how it is watched: poll the repository until `status` leaves
 * "running".
 */
export interface RepositoryRestore {
  status: "running" | "completed" | "failed";
  /** Where the checkout is being placed, in this runtime's own layout. */
  root_path?: string;
  /** git's own words when it failed — shown verbatim, it is the diagnosis. */
  error?: string;
  started_at: string;
  finished_at?: string;
}

export interface Repository {
  id: string;
  name: string;
  description: string;
  root_path: string;
  /** The git origin the working copy came from; absent for a repo with no remote on record. */
  remote_url?: string;
  project_ids?: string[];
  git_warning?: string;
  /**
   * The server's answer to "may this project's code be fetched onto this
   * machine" — true only when the folder is genuinely
   * missing here AND a git remote is on record. Never re-derive it from
   * `git_warning`: the rule lives on the server (domain.CanRestoreWorkingCopy)
   * and a folder that exists, or holds something that is not a repository, must
   * never be offered a clone.
   */
  git_restorable?: boolean;
  /** The running or last restore attempt on the server; absent when none ran. */
  git_restore?: RepositoryRestore;
  verify_command?: string;
  build_command?: string;
  test_command?: string;
  kind?: RepoKind;
  sub_repo_kinds?: string[];
  sub_projects?: RepoSubProject[];
  require_human_review?: boolean;
  automation_tests?: boolean;
  automation_task_id?: string;
  incident_policy?: IncidentPolicy;
  test_strategy?: TestStrategy;
  docs?: RepositoryDocs;
  webhook_installed?: boolean;
  mobile_platform?: MobilePlatform;
  release_engine?: ReleaseEngine;
  created_at: string;
  updated_at: string;
}

export type DeployEnv = "local" | "stage" | "preprod" | "prod";

export type TestStrategy = "local" | "stage" | "per_step";

// Mobile store deploy: the credential vault (App Store Connect / Google
// Play console auth) plus the per-repository store app registry those
// credentials unlock.
export type StoreCredentialProvider = "asc" | "google_play";

// StoreCredentialView never carries the payload (key material / service
// account JSON) — only whether a known provider is configured and when it
// was last written. One entry per known provider, always, so "declared but
// never saved" (configured: false) is a real, renderable case.
export interface StoreCredentialView {
  provider: StoreCredentialProvider;
  configured: boolean;
  updated_at: string;
}

export type MobileStorePlatform = "ios" | "android";

export type MobileStoreState = "unregistered" | "onboarding" | "test_ready" | "live";

export interface MobileStoreChecklistItem {
  key: string;
  title: string;
  done: boolean;
  verified_at?: string;
}

export interface MobileStoreApp {
  id: string;
  app_name?: string;
  tracks?: StoreTracks;
  tracks_synced_at?: string;
  repository_id: string;
  platform: MobileStorePlatform;
  identifier: string;
  store_app_id?: string;
  state: MobileStoreState;
  review_state?: string;
  last_submitted_version?: string;
  last_released_version?: string;
  checklist?: MobileStoreChecklistItem[];
  onboarding_task_id?: string;
  first_published_at?: string;
  created_at: string;
  updated_at: string;
}

// Operations console: the cross-repository deploy matrix, run history and
// audit log (domain.DeploymentRun / deployops.MatrixView / domain.OpsAuditEntry),
// plus the store app registry projection used by the all-repos apps view.
// DeployEnv is declared above (line 137) — reused rather than redeclared.
export interface DeploymentRun {
  id: string;
  repository_id: string;
  env: DeployEnv;
  run_id: number;
  run_number: number;
  workflow_file: string;
  head_sha: string;
  head_ref: string;
  status: "queued" | "in_progress" | "completed";
  conclusion: "" | "success" | "failure" | "cancelled";
  html_url: string;
  // "local" is a break-glass deploy driven from somebody's machine while
  // GitHub Actions could not run, reported back by the record_local_deploy
  // tool. Such a run has no html_url — there is no Actions run to link to.
  trigger_source: "ui" | "rollback" | "external" | "local";
  triggered_by: string;
  rollback_of_sha: string;
  started_at?: string;
  completed_at?: string;
  created_at: string;
  updated_at: string;
}

export interface MatrixCell {
  env: DeployEnv;
  configured: boolean;
  dispatchable: boolean;
  provider: string;
  health_url: string;
  auto_rollback: boolean;
  last_run?: DeploymentRun;
  rollback_sha: string;
}

export interface MatrixRepo { id: string; name: string; kind: string; cells: MatrixCell[] }
export interface MatrixView { repos: MatrixRepo[] | null; envs: DeployEnv[] }

export interface OpsAuditEntry {
  id: string;
  repository_id?: string;
  action: string;
  target: string;
  actor: string;
  detail: Record<string, string>;
  outcome: "ok" | "error";
  error: string;
  created_at: string;
}

export interface StoreAppView extends MobileStoreApp { repository_name: string }

// One app as the store console lists it, for the picker that binds a
// repository to an app. Distinct from MobileStoreApp: that row is our own
// lifecycle state for something we ship, this is a remote record we neither
// own nor persist whole.
export interface StoreAppRef {
  store_app_id: string;
  identifier: string;
  name: string;
  state?: string;
}

// listing_available is stated rather than inferred from an empty list: "this
// credential cannot enumerate" and "this account has no apps" are different
// answers, and only the first one opens the manual identifier field. The Play
// Developer API has no listing endpoint at all — that list comes from the
// separate Reporting API, which a service account may not reach.
// Why the list is empty. "not_connected" means no credential has been saved
// for this provider yet — the answer is Integrations, not a retry, and the
// manual identifier field is useless because there is nothing to verify it
// against. "listing_unsupported" means the credential is fine but the store
// will not enumerate, which is exactly when typing the identifier is the way
// through. Absent while `listing_available` is true.
export type ListingReason = "not_connected" | "listing_unsupported";

export interface StoreAppListing {
  listing_available: boolean;
  reason?: ListingReason;
  apps: StoreAppRef[];
}

export type StoreChannel = "internal" | "external" | "production";

// "approved" is App Store only: cleared review, waiting for someone to release it.
export type TrackStatus = "none" | "draft" | "in_review" | "approved" | "rolling_out" | "halted" | "live";

// has_release false means the channel is empty and every other field is
// meaningless — which is why it is stated, not inferred from a blank version.
export interface TrackRelease {
  has_release: boolean;
  version?: string;
  build?: string;
  status?: TrackStatus;
  user_fraction?: number;
  audience?: string;
  updated_at?: string;
  // A newer version queued behind this one (drafted, in review, approved but
  // not released); absent when nothing is queued.
  pending_version?: string;
  pending_status?: TrackStatus;
}

export interface StoreTracks {
  internal: TrackRelease;
  external: TrackRelease;
  production: TrackRelease;
}

// Where a mobile release is built and uploaded. "auto" is GitHub Actions with
// the paired Mac as the fallback; when neither can run, the release is blocked
// rather than quietly downgraded.
export type ReleaseEngine = "auto" | "github_actions" | "local";

export interface BuildStart {
  platform: MobileStorePlatform;
  engine: ReleaseEngine;
  artifacts: string[];
}

// Per-task test builds: TestFlight on iOS, Play internal app sharing on
// Android. queued → building → (iOS: processing) → ready; action_required
// parks a build on a decision only a person may make. dispatched is terminal:
// a release build handed to GitHub Actions, whose run is the rest of its story.
export type StoreTestBuildStatus =
  | "queued"
  | "building"
  | "processing"
  | "action_required"
  | "ready"
  | "failed"
  | "dispatched";

export interface StoreTestBuild {
  id: string;
  repository_id: string;
  platform: MobileStorePlatform;
  task_id?: string;
  task_key?: string;
  task_number?: number;
  attempt: number;
  sequence: number;
  /** iOS `<sequence>.<taskNo>.<attempt>`, Android the bare versionCode. */
  build_number: string;
  version_name?: string;
  commit_sha?: string;
  branch?: string;
  engine?: "local" | "github_actions";
  status: StoreTestBuildStatus;
  /** "export_compliance" while status is action_required. */
  failure?: string;
  store_build_id?: string;
  /** Android internal app sharing link; TestFlight has no per-build link. */
  install_url?: string;
  /** False once the signed bundle is gone from this machine: it can no longer go to a Play track. */
  has_artifact: boolean;
  /** TestFlight group ids or Play track names. A Go nil slice arrives as null. */
  groups: string[] | null;
  notes?: string;
  run_url?: string;
  log_tail?: string;
  trigger: "human_uat" | "manual" | "release";
  created_by?: string;
  created_at: string;
  updated_at: string;
  finished_at?: string;
}

export interface StoreTestBuildStart {
  builds: StoreTestBuild[] | null;
  /** Set when some platforms started and others did not. */
  error?: string;
}

export type StoreTestGroupKind = "internal" | "external" | "closed" | "open";

export interface StoreTestGroup {
  id: string;
  name: string;
  platform: MobileStorePlatform;
  kind: StoreTestGroupKind;
  /** A TestFlight internal group that receives every build on its own. */
  all_builds?: boolean;
  public_link?: string;
  /** -1 when the store does not say. */
  tester_count: number;
  auto_distribute: boolean;
  current_build?: string;
}

export interface StoreTester {
  id: string;
  email: string;
  first_name?: string;
  last_name?: string;
  state?: string;
}

export interface SimulatorDevice {
  id: string;
  name: string;
  platform: MobileStorePlatform;
  runtime?: string;
  state: string;
}

export type SimulatorRunStatus = "preparing" | "building" | "installing" | "launching" | "running" | "failed";

export interface SimulatorRun {
  id: string;
  repository_id: string;
  task_id: string;
  platform: MobileStorePlatform;
  device_id: string;
  device_name?: string;
  status: SimulatorRunStatus;
  failure?: string;
  log_tail?: string;
  started_at: string;
  finished_at?: string;
}

export type IncidentPolicy = "off" | "suggest" | "auto_fix";
export type IncidentSeverity = "critical" | "high" | "medium" | "low";
export type IncidentStatus = "open" | "triaging" | "proposed" | "fixing" | "resolved" | "ignored";

export interface IncidentEvent {
  id: string;
  incident_id: string;
  kind: string;
  message: string;
  created_at: string;
}

export interface Incident {
  id: string;
  repository_id: string;
  env: string;
  source: string;
  fingerprint: string;
  title: string;
  detail?: string;
  severity: IncidentSeverity;
  status: IncidentStatus;
  payload?: Record<string, unknown>;
  remedy?: string;
  remedy_kind?: string;
  /** Who wrote the current proposal: "auto_triage" (the rules engine's
   * first pass), "agent" or "human"; absent when unknown. */
  remedy_author?: string;
  confidence: number;
  occurrences: number;
  task_id?: string;
  first_seen_at: string;
  last_seen_at: string;
  resolved_at?: string;
  events?: IncidentEvent[];
}

export type IncidentRemedyKind = "rollback" | "code_fix" | "config" | "dependency" | "capacity" | "unknown";

export const INCIDENT_REMEDY_KINDS: IncidentRemedyKind[] = ["rollback", "code_fix", "config", "dependency", "capacity", "unknown"];

/** POST /v1/incidents/{id}/remedy's body: a proposal written by hand. The
 * server records its author as "human" when none is sent, which keeps the
 * next recurrence's machine triage from overwriting it. */
export interface IncidentRemedyInput {
  kind: IncidentRemedyKind;
  summary: string;
  steps?: string[];
  evidence?: string[];
  /** 0–100. */
  confidence: number;
  rollback?: boolean;
}

/** An alert connection as listed: the server keeps only the token's hash, so
 * no read ever carries the token. `last_used_at` is null until an alert lands. */
export interface AlertToken {
  id: string;
  label: string;
  default_env: DeployEnv;
  created_at: string;
  last_used_at: string | null;
}

export interface AlertTokenInput {
  label: string;
  /** The server uses `prod` when it is left out. */
  default_env?: DeployEnv;
}

/** POST /v1/repositories/{id}/alert-tokens's answer — the only one that holds
 * the plaintext `token`; `ingest_path` is `/v1/alerts/ingest/<token>`. */
export interface CreatedAlertToken {
  id: string;
  label: string;
  default_env: DeployEnv;
  created_at: string;
  token: string;
  ingest_path: string;
}

export type RepoKind ="backend" | "frontend" | "mobile" | "worker" | "data" | "game" | "monorepo";
export type SubRepoKind = "backend" | "frontend" | "mobile" | "worker" | "data" | "game";
export type MobilePlatform = "" | "ios" | "android" | "cross_platform";
/** One sub-project inside a monorepo: where it lives and what it is. See
 * domain.RepoSubProject on the server — distinct from `sub_repo_kinds`
 * (a deduplicated set of kinds used for pipeline job routing). */
export interface RepoSubProject {
  path: string;
  kind: SubRepoKind;
  docs?: RepositoryDocs;
  mobile_platform?: MobilePlatform;
  // Per-sub-project overrides for the repo-level test gates below. Absent
  // on any of the four means "inherit the repository-level setting" — there
  // is no separate "inherit" sentinel, just field absence.
  coverage_enabled?: boolean;
  coverage_threshold?: number;
  mutation_enabled?: boolean;
  mutation_threshold?: number;
}

/** Which reference doc a repository (or sub-project) points at, for each of
 * the four kinds. "" / absent = not set. See domain.RepositoryDocs. */
export interface RepositoryDocs {
  coding_standards?: string;
  test_standards?: string;
  architecture?: string;
  local_run?: string;
}

export type RepoDocKind = "coding_standards" | "test_standards" | "architecture" | "local_run";

export const REPO_DOC_KINDS: RepoDocKind[] = ["coding_standards", "test_standards", "architecture", "local_run"];

/** POST /v1/repositories/new body. Nothing is scanned: the repository has no
 * code yet, so its root component is created with the chosen `role` and a
 * bootstrap board task scaffolds it (when `scaffold`) and writes `docs`. */
export interface NewRepositoryRequest {
  name: string;
  owner?: string;
  description?: string;
  project_ids?: string[];
  role: ComponentRole;
  stack?: string;
  notes?: string;
  scaffold: boolean;
  docs: RepoDocKind[];
}

export interface NewRepositoryResponse {
  repository: Repository;
  component_id: string;
  task: { id: string; key: string; title: string } | null;
}

/** GET /v1/repositories/{id}/docs/task response. An empty `task_id` means no
 * docs-bundle task is currently active for the repository. */
export type RepoDocsTaskStatus = {
  task_id: string;
  task_key?: string;
  title?: string;
  column: string;
  pr_url?: string;
  pr_number?: number;
  merged?: boolean;
};

/** One directory entry the picker can navigate into or select. */
export interface RepositoryDirectoryEntry {
  name: string;
  /** Repo-relative, slash-separated. */
  path: string;
}

/** GET /v1/repositories/{id}/directories response — one folder level. */
export interface RepositoryDirectoryListing {
  /** The listed directory's own repo-relative path ("" = root). */
  path: string;
  /** The parent directory's path, or null when `path` is already the root. */
  parent: string | null;
  /** `path`'s own detected kind — defaults a manually-added sub-project. */
  kind: SubRepoKind;
  entries: RepositoryDirectoryEntry[];
}
export type Project = Repository;

// Task types are data now (task_types table), not a closed enum — see
// TaskTypeDef / api.listTaskTypes. Built-in keys (task/analiz/bug/technical/design)
// keep their special treatment only in lib/project-board's label mapping.
export type TaskType = string;

export type TaskPriority = "low" | "medium" | "high" | "critical";

/**
 * `blocks` is a planning statement (who may start work) and gates nothing.
 * `deploy_depends_on` is a shipping-order statement and IS enforced: the source
 * task's release is refused until the target is live in production.
 */
export type TaskRelationType = "blocks" | "deploy_depends_on";

export type CriterionReviewRole = "qa";

export type ReviewerVerdict = "approve" | "reject" | "pending";

/** One reviewer's standing in a code_review round. `pending` only appears on the open round, for a required reviewer that has not decided yet. */
export interface ReviewerStatus {
  agent_id?: string;
  agent_name: string;
  verdict: ReviewerVerdict;
  decided_at?: string;
  required: boolean;
}

export type ReviewRoundOutcome = "open" | "approved" | "rejected" | "closed";

/** One pass of a task through code_review; a park to blocked does not split a round. */
export interface TaskReviewRound {
  round: number;
  entered_at: string;
  left_at?: string;
  outcome: ReviewRoundOutcome;
  reviewers: ReviewerStatus[];
}

export interface TaskReviews {
  column: string;
  rounds: TaskReviewRound[];
}

export type ReviewFindingState = "open" | "fixed" | "withdrawn" | "reopened";

export interface ReviewHistorySummary {
  rounds: number;
  findings_raised: number;
  fixed: number;
  open: number;
  withdrawn: number;
  reopened: number;
  bounces: number;
  loop_guard_stops: number;
  qa_failures: number;
  open_flags: number;
}

export interface ReviewHistoryReviewer {
  agent_id?: string;
  agent_name?: string;
  human?: boolean;
  verdict: ReviewerVerdict;
  decided_at?: string;
  run_id?: string;
}

export interface ReviewHistoryMove {
  at: string;
  from: string;
  to: string;
  actor: string;
  agent_id?: string;
  agent_name?: string;
  system_reason?: string;
  bounce?: boolean;
  loop_guard?: boolean;
}

export interface ReviewHistoryRun {
  run_id: string;
  agent_id: string;
  agent_name?: string;
  status: string;
  started_at: string;
  finished_at?: string;
  summary?: string;
  base_sha?: string;
  head_sha?: string;
  files_changed?: number;
  has_trace: boolean;
}

export interface ReviewNotReviewed {
  scope: string;
  reason: string;
  kind: "declared" | "check" | "role" | "skipped" | "large" | "truncated";
  source: "declared" | "auto";
  count?: number;
  files?: string[];
  file_url?: string;
}

export interface ReviewerCoverage {
  agent_id?: string;
  agent_name: string;
  run_id?: string;
  basis: string[];
  aspects: string[];
  files_total: number;
  files_reviewed: number;
  files_opened: number;
  lines_total: number;
  lines_reviewed: number;
  diff_known: boolean;
  criteria_total?: number;
  criteria_checked?: number;
  unread_files: string[];
  unread_count: number;
  not_reviewed: ReviewNotReviewed[];
}

export interface UncoveredFile {
  path: string;
  lines?: number;
  file_url?: string;
}

export interface RoundCoverage {
  changed_files: number;
  changed_lines: number;
  diff_truncated?: boolean;
  reviewers: ReviewerCoverage[];
  nobody_reviewed: UncoveredFile[];
}

export type ReviewRoundResult = "open" | "approved" | "changes_requested" | "failed" | "passed" | "closed";

export interface ReviewHistoryRound {
  seq: number;
  number: number;
  gate: string;
  entered_at: string;
  left_at?: string;
  outcome: ReviewRoundResult;
  reviewers: ReviewHistoryReviewer[];
  from_sha?: string;
  head_sha?: string;
  raised: string[];
  fixed: string[];
  still_open: string[];
  reopened: string[];
  moves: ReviewHistoryMove[];
  fix_runs: ReviewHistoryRun[];
  loop_guard?: boolean;
  coverage?: RoundCoverage;
}

export interface ReviewHistoryFinding {
  id: string;
  gate: string;
  agent_id?: string;
  agent_name?: string;
  file?: string;
  line?: number;
  file_url?: string;
  severity?: string;
  category?: string;
  message: string;
  confidence?: string;
  criterion_id?: string;
  criterion_text?: string;
  status: ReviewFindingState;
  raised_round: number;
  fixed_round?: number;
  trail: { round: number; state: string; at: string }[];
}

export type ReviewFlagCode =
  | "agent_uncertain"
  | "sensitive_path"
  | "large_diff"
  | "unrecorded_changes"
  | "loop_guard"
  | "tests_missing"
  | "qa_no_evidence"
  | "coverage_gap";

export interface ReviewFlag {
  id: string;
  source: "agent" | "automatic";
  code: ReviewFlagCode;
  reason?: string;
  question?: string;
  file?: string;
  line?: number;
  file_url?: string;
  files?: string[];
  count?: number;
  gate?: string;
  agent_id?: string;
  agent_name?: string;
  raised_at: string;
  round?: number;
  reviewed_by?: string;
  reviewed_at?: string;
}

export interface ReviewHistory {
  task_id: string;
  summary: ReviewHistorySummary;
  rounds: ReviewHistoryRound[];
  findings: ReviewHistoryFinding[];
  flags: ReviewFlag[];
}

// One reviewer role's own verdict on a criterion. `completed` on the
// criterion is the implementer's claim; QA and PM each verify independently.
export interface CriterionCheck {
  id: string;
  criterion_id: string;
  role: CriterionReviewRole;
  agent_id?: string;
  approved: boolean;
  note?: string;
  checked_at: string;
}

export interface AcceptanceCriterion {
  id: string;
  task_id: string;
  text: string;
  position: number;
  completed: boolean;
  // Cancelled is not completed: the criterion was dropped from scope and
  // cancel_reason says why. The card shows it struck through with the reason.
  canceled: boolean;
  cancel_reason?: string;
  created_at: string;
  checks?: CriterionCheck[];
}

// The round a task was actually given, kept alongside its criteria: every case
// derived from the request — including the ones considered and rejected as
// invalid, and the ones that could not be executed.
export type TestCaseStatus = "planned" | "passed" | "failed" | "skipped" | "invalid";

export type TestCaseCategory =
  | "happy_path"
  | "boundary"
  | "negative"
  | "auth"
  | "empty_state"
  | "regression"
  | "visual"
  | "async"
  | "other";

export interface TaskTestCase {
  id: string;
  task_id: string;
  criterion_id?: string;
  title: string;
  category: TestCaseCategory;
  status: TestCaseStatus;
  expected?: string;
  actual?: string;
  evidence?: string;
  notes?: string;
  position: number;
  created_at: string;
  updated_at: string;
}

export interface TaskTestCaseInput {
  criterion_id?: string;
  title: string;
  category?: TestCaseCategory;
  status?: TestCaseStatus;
  expected?: string;
  actual?: string;
  evidence?: string;
  notes?: string;
  position?: number;
}

export interface TestCaseSummary {
  total: number;
  passed: number;
  failed: number;
  skipped: number;
  invalid: number;
  planned: number;
}

export interface AcceptanceCriterionInput {
  text: string;
  position?: number;
  completed?: boolean;
}

export interface TaskRelation {
  id: string;
  source_task_id: string;
  target_task_id: string;
  relation_type: TaskRelationType;
  target_key?: string;
  created_at: string;
}

export interface TaskRelationInput {
  target_task_id?: string;
  target_key?: string;
  relation_type: TaskRelationType;
}

export type TaskDocumentFormat = "markdown" | "html";

export interface TaskDocument {
  id: string;
  task_id: string;
  title: string;
  content: string;
  /** Absent on documents written before the field existed: those are markdown. */
  format?: TaskDocumentFormat;
  position: number;
  created_by_type: string;
  created_by_id: string;
  created_at: string;
  updated_at: string;
}

export interface CreateTaskDocumentInput {
  title: string;
  content?: string;
  format?: TaskDocumentFormat;
  position?: number;
}

export interface UpdateTaskDocumentInput {
  title?: string;
  content?: string;
  format?: TaskDocumentFormat;
  position?: number;
}

export type TaskAnnotationStatus = "open" | "submitted" | "resolved";

/**
 * A reviewer's comment pinned to a passage of a task document. The passage is
 * a text-quote selector (quote + up to 32 characters either side, whitespace
 * collapsed), not an offset, so it can re-anchor after the agent rewrites the
 * document around it.
 */
export interface TaskAnnotation {
  id: string;
  task_id: string;
  document_id: string;
  quote: string;
  prefix: string;
  suffix: string;
  body: string;
  status: TaskAnnotationStatus;
  /** The agent's answer, written when it resolves the annotation. */
  reply: string;
  created_by_type: "user" | "agent";
  created_at: string;
  updated_at: string;
  submitted_at?: string | null;
  resolved_at?: string | null;
}

export interface CreateTaskAnnotationInput {
  quote: string;
  prefix: string;
  suffix: string;
  body: string;
}

/** `status: "open"` only reopens a resolved annotation; the body is editable only while open. */
export interface UpdateTaskAnnotationInput {
  body?: string;
  status?: "open";
}

export interface SubmitTaskAnnotationsResult {
  submitted: number;
  task: BoardTask;
}

// Mirrors the server's validation limits so an oversized value is refused here
// rather than as a 400 after the user has typed a comment.
export const ANNOTATION_QUOTE_MAX = 2000;
export const ANNOTATION_BODY_MAX = 4000;
export const ANNOTATION_CONTEXT_MAX = 200;

export type TaskQuestionKind = "product" | "technical";
export type TaskQuestionStatus = "open" | "answered" | "withdrawn";

/**
 * An open question the analyst recorded on an `analiz` task
 * (`record_open_questions`). `blocking` ones park the task in `blocked` with
 * `blocked_resource: "analysis_questions"` until every one of them is
 * answered; non-blocking ones ride along to `analiz_review` and the analyst
 * proceeds on `recommended_answer` until a human overrides it.
 */
export interface TaskQuestion {
  id: string;
  task_id: string;
  key: string;
  prompt: string;
  kind: TaskQuestionKind;
  blocking: boolean;
  recommended_answer: string;
  status: TaskQuestionStatus;
  answer: string;
  answered_at?: string | null;
  submitted_at?: string | null;
  created_at: string;
  updated_at: string;
}

// Mirrors the server's validation limit (task_questions.answer).
export const TASK_QUESTION_ANSWER_MAX = 4000;

export interface SubmitTaskQuestionsResult {
  task: BoardTask;
  submitted: number;
}

/**
 * Metadata of a stored binary attachment (image/document). The bytes live in
 * Postgres and are served only by GET /v1/attachments/{id} — which requires
 * the Authorization header, so images must be fetched as blobs (see
 * useAttachmentBlob), never referenced from a raw <img src>.
 */
export interface AttachmentMeta {
  id: string;
  repository_id?: string;
  filename: string;
  content_type: string;
  size_bytes: number;
  sha256: string;
  created_by_type: string;
  created_by_id?: string;
  created_at: string;
}

export interface BoardTask {
  id: string;
  repository_id: string;
  key: string;
  task_number: number;
  title: string;
  task_type: TaskType;
  description: string;
  technical_description: string;
  initiative_project_id?: string;
  /** The monorepo component the task belongs to; absent when none is recorded. */
  component_id?: string;
  column: TaskColumn;
  position: number;
  priority: TaskPriority;
  created_by: string;
  assignee_agent_id?: string;
  created_at: string;
  updated_at: string;
  acceptance_criteria?: AcceptanceCriterion[];
  relations?: TaskRelation[];
  documents?: TaskDocument[];
  attachments?: AttachmentMeta[];
  latest_pipeline_status?: string;
  // Travels beside the status because a card whose spinner stopped has to say
  // WHY: "skipped" alone cannot tell a repo with no CI from one whose CI ran
  // out of quota while the card waited.
  latest_pipeline_gate_reason?: PipelineGateReason;
  /** Set while an agent is waiting on a human answer in blocked_session_id. */
  blocked_question?: string;
  blocked_session_id?: string;
  blocked_at?: string;
  /**
   * The shared resource the task is parked on — "llm_provider_code_quota",
   * "mobile_device", "deploy_watch", "work_order", "human_decision". Set
   * instead of blocked_session_id: nobody answers a resource block, a sweeper
   * releases it — except "human_decision", which only a human clears.
   * blocked_question then carries the resource's detail line, not a question.
   *
   * A done task can also carry a merge hold ("deploy_order", "before_deploy",
   * "delivery_profile", see lib/project-board MERGE_HOLD_RESOURCES): why the
   * merge gate refused its merge. Like "work_order" it never moves the column.
   */
  blocked_resource?: string;
  /** When the resource is expected to free up. Only timed parks have one. */
  blocked_resume_at?: string | null;
  /** When the task entered the column it is in now. Absent for tasks that predate the span ledger. */
  column_entered_at?: string;
  /** Any of the task's agent runs is in status running. Absent from servers that predate it. */
  agent_running?: boolean;
  /** Detected from the branch diff: the task changes the database schema. */
  has_migration?: boolean;
  /** The pull request opened for this task; absent until the branch is pushed. */
  pr_url?: string | null;
  pr_number?: number | null;
  /**
   * The squash commit the task's pull request was merged as. Set only once the
   * merge actually landed, which is what makes it the card's own record of the
   * merge — the merge is no longer announced in a comment.
   */
  merge_commit_sha?: string | null;
  /** Set by the stage deploy that actually applied this task's change. */
  stage_verified_at?: string;
  /** Pre-deploy checklist; posted on the task automatically when the release is dispatched. */
  before_deploy?: string;
  /**
   * When a human confirmed before_deploy's steps were performed. Absent/null
   * while before_deploy is set and unconfirmed — nothing ships the task until
   * then (domain.BoardTask.BeforeDeployPending), unless before_deploy holds
   * only the generated order note (lib/project-board isBeforeDeployPending).
   * Editing before_deploy clears it.
   */
  before_deploy_confirmed_at?: string | null;
  /** Post-deploy steps; posted automatically when the production deploy succeeds. */
  after_deploy?: string;
  /** How to undo this change; posted alongside the pre-deploy checklist. */
  rollback_plan?: string;
}

export type ProjectTask = BoardTask;

export interface InitiativeProject {
  id: string;
  name: string;
  description: string;
  created_at: string;
  updated_at: string;
}

export interface CreateBoardTaskInput {
  title: string;
  task_type?: TaskType;
  description?: string;
  technical_description?: string;
  initiative_project_id?: string;
  column?: TaskColumn;
  priority?: TaskPriority;
  created_by?: string;
  assignee_agent_id?: string;
  acceptance_criteria?: AcceptanceCriterionInput[];
  relations?: TaskRelationInput[];
  documents?: CreateTaskDocumentInput[];
  before_deploy?: string;
  after_deploy?: string;
  rollback_plan?: string;
}

export interface UpdateBoardTaskInput {
  title?: string;
  task_type?: TaskType;
  description?: string;
  technical_description?: string;
  initiative_project_id?: string | null;
  /** null clears it. Naming a merged task's component retries its release. */
  component_id?: string | null;
  column?: TaskColumn;
  position?: number;
  priority?: TaskPriority;
  /**
   * The assignee reads three spellings (`domain.Nullable` on the server):
   *
   *   omitted   leave whoever is on the card alone
   *   null      unassign
   *   a value   assign that agent (`""` also unassigns)
   *
   * This was NOT always true. The field was a plain Go pointer, where an
   * explicit `null` decodes to the same nil as an omitted key — so "clear the
   * assignee" was a silent no-op on the wire. Do not narrow the type back to a
   * shape that can only spell one of the three.
   */
  assignee_agent_id?: string | null;
  before_deploy?: string;
  after_deploy?: string;
  rollback_plan?: string;
  /**
   * Replaces the task's deploy_depends_on relations wholesale, leaving every
   * other relation type untouched. `[]` clears them; omitting the field leaves
   * them alone.
   */
  deploy_depends_on?: TaskRelationInput[];
}

export interface WorkspaceChunk {
  id: string;
  file_path: string;
  symbol_name: string;
  kind: string;
  start_line: number;
  end_line: number;
  language: string;
  signature: string;
  content: string;
  score?: number;
}

export interface WorkspaceIndex {
  id: string;
  project_id?: string;
  session_id?: string;
  /** Commit the index was built from; empty for a checkout without git. */
  commit_sha?: string;
  /** Why the clone could not be advanced to origin before the last pass. */
  sync_warning?: string;
  root_path: string;
  status: "pending" | "running" | "completed" | "failed";
  file_count: number;
  chunk_count: number;
  symbol_count: number;
  files_total: number;
  files_processed: number;
  indexed_at?: string;
  error?: string;
  /** "computer": the index is on the viewer's own computer, built with its embedding model. */
  location?: "computer";
}

/** Which embedding corpus the map projects. */
export type EmbeddingMapSource = "files" | "code";

/** RAG document corpus availability, as reported by the sources endpoint. */
export interface EmbeddingMapFilesSource {
  available: boolean;
  chunk_count: number;
  document_count: number;
}

/** One indexed repository that can be projected on its own map. */
export interface EmbeddingMapRepositorySource {
  id: string;
  name: string;
  branch: string;
  index_id: string;
  chunk_count: number;
  file_count: number;
  indexed_at?: string;
  embedding_model?: string;
  /** The index was embedded with a different model than the one configured now. */
  embedding_stale?: boolean;
  embedding_warning?: string;
}

export interface EmbeddingMapSources {
  files: EmbeddingMapFilesSource;
  repositories: EmbeddingMapRepositorySource[] | null;
}

/**
 * One chunk in the embedding map. `vector` is the PCA-reduced embedding the
 * client feeds to UMAP — not a 2D screen position.
 */
export interface EmbeddingMapPoint {
  id: string;
  group_id: string;
  group_label: string;
  chunk_index: number;
  snippet: string;
  /** Empty when the backend has no language for the chunk. */
  language?: string;
  /** Empty when the chunk is not tied to a symbol. */
  symbol?: string;
  vector: number[];
}

/** Where a code-search hit sits on the map: the sampled chunk most similar to it. */
export interface EmbeddingMapLocation {
  chunk_id: string;
  anchor_id: string;
  similarity: number;
}

export interface EmbeddingMapResponse {
  source: EmbeddingMapSource;
  /** Empty string for the RAG document source. */
  repository_id: string;
  branch: string;
  dimensions: number;
  total: number;
  sampled: number;
  truncated: boolean;
  points: EmbeddingMapPoint[] | null;
  embedding_stale?: boolean;
  embedding_warning?: string;
}

/** One registered test phone, as the settings page sees it. */
export interface MobileDeviceStatus {
  /** Empty for the env-configured fallback: it has no row to address. */
  id: string;
  name: string;
  /** "android" is the only value the cluster can drive; see the add flow. */
  platform: string;
  /** Owned by cluster config, so the UI offers no rename and no delete. */
  managed: boolean;
  configured: boolean;
  hub_url?: string;
  device_udid?: string;
  platform_version?: string;
  device_addr?: string;
  /** Secrets are reported as booleans; the API never echoes them back. */
  has_pin: boolean;
  has_token: boolean;
  /** The hub address and its token come from cluster config, so the form omits them. */
  hub_managed: boolean;
  last_connected_at?: string;
  /** Probed live: the bridge is up, and the phone is answering it. */
  hub_reachable: boolean;
  device_online: boolean;
  /** A leased phone is healthy — kept apart from offline on purpose. */
  device_busy: boolean;
  detail?: string;
  /** "settings" when registered here, "env" when config.yml still wins. */
  source?: string;
}

/**
 * Every mutation answers with the whole list rather than the one row it
 * touched, because attaching a phone can move the fallback device out of the
 * way and pairing changes a status the server re-probes for all of them; a
 * single-row reply would leave the page rendering a list it knows is stale.
 */
export interface MobileDeviceListResponse {
  devices: MobileDeviceStatus[];
}

export interface CreateMobileDeviceRequest {
  name: string;
  /** Sent explicitly even though only "android" is selectable, so an installation that later gains a macOS host needs no client change. */
  platform: string;
  /** The phone's tailnet host:port — the Tailscale IP plus the wireless-debugging port. */
  device_addr: string;
  /** null keeps the stored credential; "" clears it. */
  device_pin?: string | null;
}

export interface UpdateMobileDeviceRequest {
  /** Omitted for the env-configured device, whose name is not ours to change. */
  name?: string;
  device_addr: string;
  platform_version?: string;
  /** Same pointer semantics as on create: omitted/null keeps, "" clears. */
  device_pin?: string | null;
}

export interface AppSettings {
  workspace_root: string;
  default_language: string;
  pipeline_container_runtime?: string;
  boilerplate_catalog_repo?: string;
  /** Concurrency caps for the board runner; 0 (or absent) means unlimited. */
  max_concurrent_agents?: number;
  max_concurrent_tasks?: number;
}

export interface GitHubConnectionStatus {
  connected: boolean;
  login?: string;
  detail?: string;
  /** Scopes a classic token lacks among the needed ones — "workflow" blocks every CI file push. */
  missing_scopes?: string[];
  /** A fine-grained token: its permissions cannot be read back, only reminded. */
  fine_grained?: boolean;
  /** "app" for a GitHub App connection made with a device code, "token" for a pasted one. */
  mode?: "app" | "token";
  /** A GitHub App is configured, so "Connect with GitHub" can start. */
  app_available?: boolean;
  /** The app is authorized but installed on no account, so it reaches no repository yet. */
  needs_install?: boolean;
  install_url?: string;
  /** The app connection lapsed (unused for six months, or revoked); connect again. */
  expired?: boolean;
}

export type GitHubRunnerState = "stopped" | "installing" | "starting" | "idle" | "busy" | "error";

export interface GitHubRunnerRepoStatus {
  repo: string;
  state: GitHubRunnerState;
  /** The job running now (state "busy"). */
  job?: string;
  last_job?: string;
  /** GitHub's own result word: Succeeded, Failed, Canceled. */
  last_result?: string;
  last_finished_at?: string;
  /** Why it stopped (state "error"); words it from settings.github.runner.errors. */
  error_code?: string;
  /** GitHub's or the runner's own sentence for it. */
  error_detail?: string;
}

/** This computer as a self-hosted GitHub Actions runner. */
export interface GitHubRunnerStatus {
  /** False where this install cannot run one: no data directory, or no runner package for this platform. */
  supported: boolean;
  enabled: boolean;
  /** The labels a workflow's runs-on names to send a job here. */
  labels: string[];
  version: string;
  repos: GitHubRunnerRepoStatus[];
  /** The GitHub repositories of this install's projects. */
  candidates: string[];
}

/** The device-flow sign-in in progress: the code to type and where. */
export interface GitHubDeviceFlow {
  id: string;
  user_code: string;
  verification_uri: string;
  expires_at: string;
  interval_seconds: number;
  state: "pending" | "authorized" | "expired" | "denied";
  login?: string;
  error?: string;
}


export interface GitHubOwner {
  login: string;
  type: "user" | "org";
}

export interface GitHubRepoInfo {
  name: string;
  full_name: string;
  clone_url: string;
  default_branch: string;
  private: boolean;
  description: string;
}

// "claude_code", "cursor_agent", "antigravity" and "opencode" are not HTTP
// endpoints: a task on an agent with one of these providers is handed to a
// headless CLI session on this host, which carries its own subscription auth.
// They are therefore selectable on an AGENT only — the LLM settings page
// (connect / test / activate / embed) rejects them server-side, because there
// is no base URL and no key to reach.
export type LLMProviderType =
  | "local"
  | "openai"
  | "groq"
  | "gemini"
  | "anthropic"
  | "claude_code"
  | "cursor_agent"
  | "antigravity"
  // The OpenCode CLI, run the same way as the other three host-executed ones.
  | "opencode";

export interface LLMProviderDefinition {
  type: LLMProviderType;
  label: string;
  description: string;
  default_base_url: string;
  default_model: string;
  requires_api_key: boolean;
  base_url_required: boolean;
  model_required: boolean;
  default_timeout_seconds: number;
  /**
   * The provider is a PROCESS on the runner host rather than an endpoint on the
   * network. Optional because an older server omits it; treat a missing value
   * as false and fall back to {@link HOST_EXECUTED_PROVIDERS}.
   */
  host_executed?: boolean;
  /**
   * The provider can actually run work today. False means it is DECLARED but
   * not yet built — listed so the UI can show what is coming, and refused by
   * the server anywhere it would be connected, activated or put on an agent.
   *
   * Optional because a server that predates the flag omits it; treat a missing
   * value as available, since every provider such a server knows about is.
   */
  available?: boolean;
}

/**
 * A local agent CLI, named by the on-disk catalog layout it reads rather than
 * by its provider. See the server's domain.AgentCLIFlavor for why the two are
 * kept as separate words.
 */
export type AgentCLIFlavor = "claude" | "cursor" | "antigravity" | "opencode";

/**
 * One connected local agent CLI.
 *
 * Connecting is not the same act as connecting an HTTP provider, which is why
 * it has its own endpoints: there is no base URL and no key, and what "connect"
 * does is verify the binary on the runner host holds a session and write every
 * enabled agent's role, rules and skills to disk in the layout that binary
 * discovers on its own.
 *
 * Several flavors can be connected at once, one row each.
 */
export interface AgentCLIConnection {
  flavor: AgentCLIFlavor;
  provider_type: LLMProviderType;
  /** Evidence of what was verified, not configuration the client acts on. */
  binary_path: string;
  binary_version: string;
  /**
   * Where the connect-time catalog snapshot was written. NOT what a board run
   * reads — a run materialises its own agent from the database at dispatch —
   * so it is shown for inspection and never treated as the live catalog.
   */
  catalog_path: string;
  agent_count: number;
  skill_count: number;
  connected_at: string;
}

export interface AgentCLIFlavorView {
  flavor: AgentCLIFlavor;
  provider_type: LLMProviderType;
  label: string;
  available: boolean;
  connected: boolean;
  /** What an agent set to "default model" runs on; empty = the CLI's own. */
  default_model: string;
}

export interface AgentCLIState {
  /**
   * Empty when nothing is connected, which is a normal state and not an
   * error. May hold more than one entry — connecting a flavor no longer
   * disconnects any other.
   */
  connections: AgentCLIConnection[];
  flavors: AgentCLIFlavorView[];
}

/**
 * The failure kinds `POST /v1/agent-cli/:flavor/connect` distinguishes, carried
 * in ApiError.type.
 *
 * They are separate because their fixes are: a CLI that was never installed
 * sends the user to an installer, one that is installed and signed out sends
 * them to a login, and a provider with no executor cannot be fixed at all. A
 * single "connect failed" message is the wrong advice for two of the three.
 */
export type AgentCLIErrorKind =
  | "agent_cli_binary_missing"
  | "agent_cli_unauthenticated"
  | "provider_unavailable";

export interface LLMProviderConfig {
  provider_type: LLMProviderType;
  base_url: string;
  default_model: string;
  timeout_seconds: number;
  configured: boolean;
  has_api_key: boolean;
  updated_at: string;
}

export interface LLMProviderView {
  definition: LLMProviderDefinition;
  config: LLMProviderConfig;
  active: boolean;
}

export interface LLMEndpoint {
  id: string;
  name: string;
  base_url: string;
  default_model: string;
  timeout_seconds: number;
  configured: boolean;
  has_api_key: boolean;
  created_at: string;
  updated_at: string;
}

export interface SaveLLMEndpointRequest {
  name: string;
  base_url: string;
  default_model: string;
  api_key: string;
  timeout_seconds: number;
}

export interface LLMProvidersResponse {
  active_provider: LLMProviderType | string;
  providers: LLMProviderView[];
  endpoints: LLMEndpoint[];
}

export interface LLMProviderHealthItem {
  provider_type: LLMProviderType;
  label: string;
  configured: boolean;
  active: boolean;
  status: "ok" | "error" | "disconnected";
  message?: string;
}

export interface HealthResponse {
  status: string;
  llm: string;
  providers?: LLMProviderHealthItem[];
}

// Model alanı yoktur: sağlayıcı bağlanırken model sorulmaz. Sunucu kayıtlı
// değeri korur, ilk kurulumda tanımın varsayılanını kullanır. Model seçimi
// ajan bazında yapılır.
export interface ConnectLLMProviderRequest {
  base_url: string;
  api_key: string;
  timeout_seconds: number;
  default_model?: string;
}

export interface SessionMessage {
  id: string;
  role: string;
  content: string;
  created_at: string;
  clarification?: ClarificationRequest;
  attachments?: AttachmentMeta[];
}

export type SessionActionEntity =
  | "board_task"
  | "task_comment"
  | "task_document"
  | "acceptance_criterion"
  | "initiative_project"
  | "repository"
  | "release";

/**
 * One board record an agent created or changed inside a chat. Persisted so the
 * conversation keeps its history of actions — the agent loop's tool trace does
 * not outlive a single turn.
 */
export interface SessionAction {
  id: string;
  session_id: string;
  run_id?: string;
  agent_id?: string;
  tool_name: string;
  verb: string;
  entity_kind: SessionActionEntity;
  entity_id?: string;
  entity_key?: string;
  title?: string;
  column?: string;
  priority?: string;
  repository_id?: string;
  is_error: boolean;
  created_at: string;
}

/** Background work the chat agent started and will answer again about when it ends. */
export interface SessionWake {
  id: string;
  session_id: string;
  kind: string;
  ref_id: string;
  label: string;
  created_at: string;
  expires_at: string;
}

export interface SessionRun {
  id: string;
  session_id?: string;
  request_id: string;
  status: string;
  model?: string;
  started_at: string;
  completed_at?: string;
}

export interface SessionStep {
  id: string;
  run_id: string;
  step_type: string;
  /** Backend may serialize this as JSON null for payload-less steps. */
  payload: Record<string, unknown> | null;
  created_at: string;
}

export interface FileRecord {
  id: string;
  filename: string;
  content_type: string;
  size_bytes: number;
  created_at: string;
}

export interface ClarificationOption {
  id: string;
  label: string;
}

export interface ClarificationQuestion {
  id: string;
  prompt: string;
  allow_multiple?: boolean;
  /** Multi-select only: the most options that may be picked ("up to 3 countries"). */
  max_selections?: number;
  options: ClarificationOption[];
}

export interface ClarificationRequest {
  context?: string;
  questions: ClarificationQuestion[];
}

export interface AgentResponse {
  message: { role: string; content: string };
  usage?: { prompt_tokens: number; completion_tokens: number; total_tokens: number };
  clarification?: ClarificationRequest;
}

export interface LLMModel {
  id: string;
  object: string;
  /**
   * Display name for the row, when the id alone does not read as one.
   *
   * Only the host-executed claude_code catalog sends it, and there it carries
   * the whole meaning of one entry: the "let the CLI choose its own model" row
   * has an EMPTY id (nothing is passed to `claude --model`) and is nothing but
   * its label. Absent for every HTTP provider — fall back to the id.
   */
  label?: string;
}

export interface Skill {
  id: string;
  agent_id: string;
  name: string;
  description: string;
  category: string;
  tags: string[];
  content: string;
  enabled: boolean;
  /** null = a general skill, not part of any tech stack. */
  tech_stack_id: string | null;
  created_at: string;
}

export interface TechStack {
  id: string;
  agent_id: string;
  name: string;
  description: string;
  position: number;
  created_at: string;
}

export interface Agent {
  id: string;
  name: string;
  description: string;
  subagent_type: string;
  system_prompt: string;
  provider_type: LLMProviderType | "";
  model: string;
  model_heavy: string;
  tool_policy: ToolPolicy;
  skill_ids: string[];
  enabled: boolean;
  self_evolution_enabled: boolean;
  // Optional: the UI does not edit them, but every PUT must carry them back or
  // the server resets the agent's CLI turn cap and effort to their defaults.
  max_turns?: number;
  effort?: string;
  catalog_slug?: string;
  catalog_etag?: string;
  // Optional because a server older than this feature omits them; absent reads
  // as "born connected to the catalog" in the settings page.
  auto_pull_agent_updates?: boolean;
  keep_skills_updated?: boolean;
  // Optional: an older server omits them; empty/false = the built-in trailers.
  commit_coauthor?: string;
  commit_coauthor_disabled?: boolean;
  created_at: string;
}

// The two catalog sync gates are optional on write so a partial save that never
// meant to touch them (e.g. the performance page's model swap) cannot quietly
// switch a synced agent back to "auto-pull everything".
export type AgentInput = Omit<
  Agent,
  "id" | "created_at" | "skill_ids" | "auto_pull_agent_updates" | "keep_skills_updated"
> &
  Partial<Pick<Agent, "auto_pull_agent_updates" | "keep_skills_updated">>;

export interface CatalogSyncResult {
  repo_ref: string;
  created: number;
  updated: number;
  merged: number;
  skipped: number;
  pending: number;
}

export interface CatalogSyncState {
  repo_ref: string;
  last_sync_at: string;
  last_error?: string;
  last_summary?: CatalogSyncResult | null;
  pending_count: number;
  updated_at: string;
}

/** A catalog sync in flight. `skills_total` is the current agent's new skills to index — the slow part — and stays 0 on a pass with nothing new. */
export interface CatalogSyncProgress {
  running: boolean;
  started_at?: string;
  agent?: string;
  new_agent: boolean;
  agents_done: number;
  agents_total: number;
  skills_done: number;
  skills_total: number;
  agents_added?: string[];
}

export interface CatalogPending {
  id: string;
  agent_slug: string;
  agent_name: string;
  kind: string;
  name: string;
  action: string;
  reason: string;
  created_at: string;
}

export interface OrchestratorRule {
  id: string;
  agent_id: string;
  name: string;
  content: string;
  priority: number;
  enabled: boolean;
  created_at: string;
}

export interface AgentTemplate {
  id: string;
  name: string;
  description: string;
  subagent_type: string;
  system_prompt: string;
  provider_type: LLMProviderType | "";
  model: string;
  tool_policy: ToolPolicy;
  skills: { name: string; description: string; category: string; content: string; enabled: boolean }[];
  rules: { name: string; content: string; priority: number; enabled: boolean }[];
  kpis: CreateKPIInput[];
  self_evolution_enabled: boolean;
  built_in: boolean;
  created_at: string;
  updated_at: string;
}

export interface AgentKPI {
  id: string;
  agent_id: string;
  metric_key: string;
  name: string;
  description: string;
  period: "daily" | "weekly" | "monthly";
  target_full: number;
  target_half: number;
  weight: number;
  enabled: boolean;
  created_at: string;
  updated_at: string;
}

export type CreateKPIInput = Omit<AgentKPI, "id" | "agent_id" | "created_at" | "updated_at">;

export interface KPIMetricInfo {
  key: string;
  label: string;
  description: string;
  unit: string;
  direction: "lower_better" | "higher_better";
}

export interface AgentKPIResult {
  id: string;
  kpi_id: string;
  agent_id: string;
  period_start: string;
  period_end: string;
  measured_value: number;
  attainment: number;
  computed_at: string;
}

export interface AgentPerformanceScore {
  id: string;
  agent_id: string;
  score: number;
  runs_total: number;
  runs_passed: number;
  runs_revised: number;
  updated_at: string;
}

export interface AgentScoreEvent {
  id: string;
  agent_id: string;
  task_id?: string;
  event_type: string;
  delta: number;
  score_after: number;
  reason?: string;
  created_at: string;
}

export interface AgentPerformance {
  score?: AgentPerformanceScore;
  events?: AgentScoreEvent[];
  kpis?: AgentKPI[];
  kpi_results?: AgentKPIResult[];
  kpi_composite?: number;
}

/** Which of the four memory buckets a record sits in. */
export type MemoryScope = "agent_global" | "agent_project" | "team_global" | "team_project";

export interface AgentMemory {
  id: string;
  agent_id: string;
  /** Set when the memory only applies inside that repository. */
  repository_id?: string;
  content: string;
  category: string;
  scope: MemoryScope;
  source: string;
  created_at: string;
  updated_at: string;
}

export interface MemoryInput {
  content: string;
  category?: string;
  /** Omit for a global memory, set to bind the memory to one repository. */
  repository_id?: string;
}

/** Repository dimension of a memory listing. */
export type MemoryRepoScope = "any" | "project" | "global" | "visible";

export interface MemoryScopeFilter {
  repositoryId?: string;
  repoScope?: MemoryRepoScope;
}

/** One team memory that was turned into a skill on the listed agents. */
export interface MemoryPromotion {
  memory_id: string;
  skill_name: string;
  agents: string[];
}

export interface MemoryPromotionResult {
  scanned: number;
  promoted: MemoryPromotion[];
}

/** One proposed memory→skill move, shown for approval before anything is written. */
export interface MemoryPromotionCandidate {
  memory_id: string;
  memory_content: string;
  skill_name: string;
  description: string;
  category: string;
  content: string;
  agents: string[];
}

/** What a promotion WOULD do. Producing it writes nothing. */
export interface MemoryPromotionPlan {
  scanned: number;
  candidates: MemoryPromotionCandidate[];
  agents: string[];
}

function memoryScopeParams(filter: MemoryScopeFilter): URLSearchParams {
  const params = new URLSearchParams();
  if (filter.repositoryId) params.set("repository_id", filter.repositoryId);
  if (filter.repoScope) params.set("repo_scope", filter.repoScope);
  return params;
}

export interface EvolutionEvent {
  id: string;
  reflection_id?: string;
  agent_id: string;
  change_type: string;
  target_kind: string;
  target_id?: string;
  target_name: string;
  before?: unknown;
  after?: unknown;
  reverted_event_id?: string;
  score_at_change: number;
  impact: "pending" | "effective" | "regressed" | "neutral" | "insufficient_data";
  impact_evaluated_at?: string;
  created_at: string;
}

export interface PerformanceSnapshot {
  score: number;
  kpi_composite: number;
  /** metric_key -> attainment (0..1). */
  kpis?: Record<string, number>;
  /** 0..1. */
  golden_pass_rate?: number;
  /** 0..1. The rate this snapshot's golden_pass_rate is compared against. */
  golden_pass_rate_before?: number;
  captured_at: string;
}

export type ReflectionOutcome =
  | "applied"
  | "rejected"
  | "skipped"
  | "failed"
  | "rolled_back"
  | "not_applied"
  | "not_adopted";

export type ReflectionDimension = "procedure" | "domain";

export type ProbeVerdict = "helped" | "hurt" | "no_effect" | "confounded";

interface ReflectionCatalogCounts {
  skills: number;
  rules: number;
  memories: number;
  skill_budget: number;
  rule_budget: number;
}

export interface ReflectionChange {
  kind: "skill" | "rule" | "memory" | "revert";
  action: "create" | "update" | "delete" | "revert";
  name: string;
  target_id?: string;
  reason?: string;
  dimension?: ReflectionDimension;
  outcome: ReflectionOutcome;
  /** How the change did when it was rehearsed; absent when nothing probed it. */
  verdict?: ProbeVerdict;
  detail?: string;
  event_id?: string;
}

export interface ReflectionProbeCase {
  kind: "golden" | "task" | "chat";
  title: string;
  measured: boolean;
}

export interface ReflectionProbeVariant {
  label: "procedure" | "domain" | "all";
  changes: number;
  wins: number;
  losses: number;
  ties: number;
  golden_losses: number;
  accepted: boolean;
}

/** What decided the skill/rule changes. Older reflections (applied first,
 *  rolled back on a worse golden run) carry only the rates, keep and
 *  rolled_back; a probed one never wrote what it did not adopt. */
export interface ReflectionGate {
  before_rate?: number;
  after_rate?: number;
  keep: boolean;
  reason?: string;
  rolled_back: number;
  probed?: boolean;
  unmeasured?: boolean;
  adopted?: ReflectionProbeVariant["label"];
  not_adopted?: number;
  cases?: ReflectionProbeCase[];
  variants?: ReflectionProbeVariant[];
}

export interface ReflectionLesson {
  cue: string;
  lesson: string;
  evidence: string;
  confidence: string;
}

export interface ReflectionDecision {
  /** Model's markdown prose. */
  analysis?: string;
  /** 2-4 sentence summary. */
  self_assessment?: string;
  /** Previous analysis' snapshot ("before"). */
  baseline?: PerformanceSnapshot;
  catalog_before: ReflectionCatalogCounts;
  catalog_after: ReflectionCatalogCounts;
  /** `null` on the wire, not `[]`: a decision that changed nothing is stored
   *  with a nil slice, and Go marshals that as null. */
  changes: ReflectionChange[] | null;
  gate?: ReflectionGate;
  lesson?: ReflectionLesson;
  /** An older analysis parsed after the fact; its proposals were never applied. */
  legacy?: boolean;
}

/** A fixed prompt every skill/rule change is rehearsed on before it is
 *  written; it passes when the answer contains every expected string. */
export interface GoldenTask {
  id: string;
  agent_id: string;
  name: string;
  prompt: string;
  /** `null` on the wire when the task was saved without any. */
  expected: string[] | null;
  enabled: boolean;
  created_at: string;
  updated_at: string;
}

export interface GoldenTaskInput {
  name: string;
  prompt: string;
  expected: string[];
  enabled: boolean;
}

export function isEvolutionDisabledError(e: unknown): boolean {
  return e instanceof ApiError && e.status === 409 && e.type === "evolution_disabled";
}

export interface AgentReflection {
  id: string;
  agent_id: string;
  trigger: string;
  status: "running" | "completed" | "failed";
  window_start: string;
  window_end: string;
  summary: string;
  performance_snapshot?: PerformanceSnapshot;
  raw_output?: string;
  decision?: ReflectionDecision;
  error?: string;
  created_at: string;
  completed_at?: string;
}

export interface VerificationResult {
  passed: boolean;
  issues: string[];
  summary: string;
}

export interface PlanTask {
  id: string;
  task_key: string;
  title: string;
  description: string;
  agent_id: string;
  skill_ids: string[];
  tool_names?: string[];
  depends_on: string[];
  status: string;
  result?: string;
  error?: string;
}

export interface OrchestrationPlan {
  id: string;
  run_id: string;
  status: string;
  summary: string;
  purpose?: string;
  goal?: string;
  verification?: VerificationResult;
  tasks: PlanTask[];
}

export type SkillInput = Omit<Skill, "id" | "created_at" | "agent_id">;
export type TechStackInput = Omit<TechStack, "id" | "created_at" | "agent_id">;
export type TechStackPatch = Partial<TechStackInput>;
export type OrchestratorRuleInput = Omit<OrchestratorRule, "id" | "created_at" | "agent_id">;

export const MASKED_SECRET_VALUE = "••••••";

export interface MCPEnvSchemaField {
  key: string;
  label?: string;
  secret?: boolean;
  placeholder?: string;
}

/** "all": every agent whose tool policy names no MCP servers; "listed": only agents that name it. */
export type MCPAccess = "all" | "listed";

export type MCPAuthStatus = "none" | "oauth_connected" | "oauth_needed" | "oauth_expired";

export interface MCPServer {
  id: string;
  enabled: boolean;
  transport: string;
  command?: string;
  args?: string[];
  env?: Record<string, string>;
  url?: string;
  headers?: Record<string, string>;
  allowed_tools?: string[];
  // Optional because a server older than the access mode omits it; absent
  // reads as "all", which is what every server was before.
  access?: MCPAccess;
  created_at: string;
}

export interface MCPConfigField {
  key: string;
  location: "env" | "headers" | "args";
  secret?: boolean;
  required?: boolean;
  description?: string;
}

export interface MCPServerView extends MCPServer {
  connected: boolean;
  tool_count: number;
  tools?: string[];
  status: "disabled" | "connected" | "error" | "needs_config";
  last_error?: string;
  env_schema?: MCPEnvSchemaField[];
  secret_fields?: string[];
  config_fields?: MCPConfigField[];
  missing_config?: MCPConfigField[];
  auth?: MCPAuthStatus;
}

export interface MCPServerListResponse {
  servers: MCPServerView[];
  count?: number;
  /** The loopback callback a hand-registered OAuth client must allow; empty without OAuth. */
  oauth_redirect_uri?: string;
}

export interface MCPOAuthStartInput {
  client_id?: string;
  client_secret?: string;
}

export interface MCPOAuthStart {
  authorization_url: string;
  expires_at: string;
}

export type MCPServerCreateInput = Omit<MCPServer, "created_at">;

export interface MCPServerUpdateInput {
  enabled: boolean;
  transport: string;
  command?: string;
  args?: string[];
  env?: Record<string, string>;
  url?: string;
  headers?: Record<string, string>;
  allowed_tools?: string[];
  access?: MCPAccess;
  secrets?: Record<string, string>;
}

export type MCPServerInput = MCPServerCreateInput;

const ORCHESTRATE_STORAGE = "bridge_orchestrate";
const LOCALE_STORAGE = "bridge_locale";

/** The language picked in Settings; until one is picked, the device's own. */
export function getStoredLocale(): string {
  return localStorage.getItem(LOCALE_STORAGE) ?? deviceLang();
}

export function setStoredLocale(value: string) {
  localStorage.setItem(LOCALE_STORAGE, value);
}

/**
 * Auth headers for a call to the local server. Exported so non-JSON endpoints
 * authenticate the same way as `request` instead of rolling their own.
 */
export function authHeaders(extra: Record<string, string> = {}): Record<string, string> {
  const token = getApiToken();
  if (token) {
    return { ...extra, Authorization: `Bearer ${token}` };
  }
  return extra;
}

export function getStoredOrchestrate(): boolean {
  return localStorage.getItem(ORCHESTRATE_STORAGE) === "true";
}

export function setStoredOrchestrate(value: boolean) {
  localStorage.setItem(ORCHESTRATE_STORAGE, String(value));
}



// How long one attempt may hang before it is given up on. A request with no
// deadline is the difference between "slow" and "broken": a proxy that accepts
// the connection and then never answers left every page of this app on its
// skeleton forever, with no error and nothing to retry. Reads are cheap to
// repeat so they are cut short quickly; a write is given far longer because
// abandoning it says nothing about whether the server applied it.
const READ_TIMEOUT_MS = 20000;
// Generous, because the slowest legitimate writes here are minutes-scale: an
// embedding reindex over every skill, a provider connection test that has to
// reach the model. The number is a liveness check, not a latency budget.
const WRITE_TIMEOUT_MS = 180000;

// TimeoutError, not AbortError: isAbortError (lib/errors) means "we cancelled
// this on purpose, stay quiet", and a deadline the user never asked for must
// surface as a real failure.
function isTimeoutError(error: unknown): boolean {
  return (
    typeof error === "object" &&
    error !== null &&
    (error as { name?: unknown }).name === "TimeoutError"
  );
}

// One deadline per attempt, combined with whatever signal the caller already
// owns so an explicit abort still wins.
function withTimeout(init: RequestInit, timeoutMs: number): RequestInit {
  if (!timeoutMs || typeof AbortSignal === "undefined" || !AbortSignal.timeout) {
    return init;
  }
  const deadline = AbortSignal.timeout(timeoutMs);
  const signal =
    init.signal && AbortSignal.any ? AbortSignal.any([init.signal, deadline]) : deadline;
  return { ...init, signal };
}

function fetchWithTimeout(url: string, init: RequestInit, timeoutMs = 0): Promise<Response> {
  return fetch(url, withTimeout(init, timeoutMs));
}

// ApiError carries the backend's machine-readable `error.type` alongside the
// message, so a caller can tell apart causes that share a status code — an
// exhausted provider quota and a rejected API key both arrive as a 400 here.
// It stays an Error subclass, so `e instanceof Error ? e.message : …` callers
// keep working untouched.
export class ApiError extends Error {
  readonly status: number;
  readonly type: string;
  readonly fields?: Record<string, string>;
  /** The whole JSON error body, for a coded error that carries more than a
   * message (too_many_environments' `matched` / `max_environments`). */
  readonly details?: Record<string, unknown>;

  constructor(message: string, status: number, type = "", fields?: Record<string, string>, details?: Record<string, unknown>) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.type = type;
    this.fields = fields;
    this.details = details;
  }
}

function stringMap(value: unknown): Record<string, string> | undefined {
  if (!value || typeof value !== "object" || Array.isArray(value)) return undefined;
  const out: Record<string, string> = {};
  for (const [k, v] of Object.entries(value)) {
    if (typeof v === "string") out[k] = v;
  }
  return Object.keys(out).length > 0 ? out : undefined;
}

// Every non-2xx carries a JSON error body: {"error": {"message": "...", "type": "..."}}.
// The type is the machine-readable half — callers switch on it rather than on
// prose, so a reworded message is not a client-visible change.
async function apiErrorFrom(res: Response): Promise<ApiError> {
  const text = await res.text();
  let message = text;
  let type = "";
  let fields: Record<string, string> | undefined;
  let details: Record<string, unknown> | undefined;
  try {
    const parsed = JSON.parse(text) as {
      error?: string | { message?: string; type?: string };
      code?: string;
      fields?: unknown;
    };
    if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) details = parsed as Record<string, unknown>;
    fields = stringMap(parsed.fields);
    if (typeof parsed.error === "string") {
      message = parsed.error;
    } else {
      message = parsed.error?.message ?? text;
      type = parsed.error?.type ?? "";
    }
    // Some coded errors (e.g. the cloud endpoints' cloud_auth) carry the code
    // only at the top level, `{error, code}`, rather than nested in error.type.
    if (!type && parsed.code) type = parsed.code;
  } catch {
    /* keep text */
  }
  return new ApiError(message || `HTTP ${res.status}`, res.status, type, fields, details);
}

/** A cloud account's provider rejected the stored credential — the UI says
 * "reconnect" rather than the generic action-failed toast. */
export function isCloudAuthError(e: unknown): boolean {
  return e instanceof ApiError && e.status === 400 && e.type === "cloud_auth";
}

/** The MCP server's authorization server cannot register a client by itself; ask for a client id. */
export function isOAuthClientRequiredError(e: unknown): boolean {
  return e instanceof ApiError && e.status === 400 && e.type === "oauth_client_required";
}

export type ReadinessStepId =
  | "scan"
  | "toolchain"
  | "index"
  | "guide"
  | "tests"
  | "ci"
  | "delivery"
  | "observability"
  | "findings"
  | "design"
  | "store";

export type ReadinessStatus = "done" | "todo" | "running" | "blocked" | "skipped" | "unknown";
export type ReadinessAction = "run" | "task" | "navigate" | "desktop";

export interface ReadinessTask {
  id: string;
  key: string;
  title: string;
  column: string;
}

export interface ReadinessStep {
  id: ReadinessStepId;
  status: ReadinessStatus;
  action: ReadinessAction;
  depends_on: string[];
  reason?: string;
  facts?: Record<string, unknown>;
  task?: ReadinessTask;
}

export interface RepositoryReadiness {
  repository_id: string;
  steps: ReadinessStep[];
  done: number;
  skipped: number;
  total: number;
  complete: boolean;
  dismissed: boolean;
  run_all: { tasks: number; runs: number; steps: ReadinessStepId[] };
}

export interface ReadinessRunResult {
  step: ReadinessStepId;
  task?: ReadinessTask;
  started: boolean;
}

async function request<T>(path: string, init: RequestInit = {}, deadlineMs?: number): Promise<T> {
  const headers: Record<string, string> = {
    ...(init.headers as Record<string, string>),
  };
  if (init.body && !headers["Content-Type"]) {
    headers["Content-Type"] = "application/json";
  }
  const method = (init.method ?? "GET").toUpperCase();
  const timeoutMs = deadlineMs ?? (method === "GET" || method === "HEAD" ? READ_TIMEOUT_MS : WRITE_TIMEOUT_MS);
  let res: Response;
  try {
    res = await fetchWithTimeout(apiUrl(path), { ...init, headers: authHeaders(headers) }, timeoutMs);
  } catch (e) {
    if (isTimeoutError(e)) {
      // 408 so callers can recognise it; the message is what the toast shows.
      throw new ApiError("The server did not answer in time. Please try again.", 408, "timeout");
    }
    throw e;
  }
  if (!res.ok) {
    throw await apiErrorFrom(res);
  }
  if (res.status === 204 || res.status === 205) {
    return undefined as T;
  }
  // Bazı uçlar gövdesiz/gövdesi düz metin döner (ör. 202 "Accepted").
  // Boş ya da JSON olmayan gövdeyi JSON.parse'a sokup patlamayalım.
  const body = await res.text();
  if (!body) {
    return undefined as T;
  }
  const contentType = res.headers.get("content-type") ?? "";
  if (!contentType.includes("json")) {
    return undefined as T;
  }
  return JSON.parse(body) as T;
}

/** Whose FigCraft file: a design task's own, or a project's / repository's design system file. */
export type DesignFileScope = "task" | "project" | "repository";

export interface DesignFileFrame {
  id: number;
  name: string;
  width: number;
  height: number;
}

export interface DesignFilePage {
  id: number;
  name: string;
  frames: DesignFileFrame[];
}

export interface DesignFileManifest {
  path: string;
  exists: boolean;
  installed: boolean;
  name?: string;
  pages: DesignFilePage[];
  modified?: number;
  error?: string;
}

// prompt_tokens is the TOTAL prompt; cache_read/cache_write are subsets of it.
export interface UsageTotals {
  calls: number;
  prompt_tokens: number;
  completion_tokens: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
}

// "cli" is a host agent CLI session (Claude Code, Cursor, …), "api" one call to
// a connected provider, "embedding" an indexing/search vector (estimated tokens).
export type UsageKind = "api" | "cli" | "embedding";

export type UsageByModel = {
  kind: UsageKind;
  provider: string;
  model: string;
  /** The agent named no model: this is the provider default or what the CLI reported. */
  model_from_default?: boolean;
} & UsageTotals;

export type UsageByDay = { day: string } & UsageTotals;

export interface UsageSummary {
  days: number;
  timezone: string;
  from: string;
  to: string;
  generation: UsageTotals;
  embedding: UsageTotals;
  by_model: UsageByModel[] | null;
  daily: UsageByDay[] | null;
}

export interface BillingStatus {
  plan_name: string;
  unlimited: boolean;
  usd_budget: number;
  usd_spent: number;
  token_budget: number;
  token_budget_used: number;
  token_remaining: number;
  raw_tokens_used: number;
  exhausted: boolean;
  period_start: string;
  reset_at: string;
  /** The server declares this plan read-only; the edit controls stay hidden. */
  managed?: boolean;
}

export interface BillingPlan {
  name: string;
  usd_budget: number;
  period_days: number;
  period_start: string;
  display_token_rate: number;
  updated_at: string;
}

export interface ModelPrice {
  model: string;
  usd_per_1m_prompt: number;
  usd_per_1m_completion: number;
  updated_at?: string;
}

// @-mention the user picked from the composer autocomplete: exact entity
// reference sent alongside the human-readable message text.
export type MessageMention = {
  kind: "agent" | "project" | "repository";
  id: string;
  name: string;
};

/**
 * URL of an attachment's raw bytes. NOTE: the endpoint requires the
 * Authorization header, which <img src> / plain anchors cannot send — use
 * api.fetchAttachmentBlob (or useAttachmentBlob) and an object URL instead.
 * Exported for the download path, which re-fetches through authHeaders anyway.
 */
export function attachmentUrl(id: string): string {
  return apiUrl(`/v1/attachments/${id}`);
}

// ---------------------------------------------------------------------------
// Project model: Project → Repository → Component → Check/Link.
// Mirrors server/internal/domain/project_model.go and project_model_requests.go
// JSON tags exactly (Phase 1 HTTP contract). Every detected field is a
// Fact<T>: effective value = override ?? detected; "edited by you" = override
// present; PATCHing a field to `null` clears the override (revert to
// detected), an absent field is left untouched, and JSON.stringify already
// drops `undefined` keys, so the three patch spellings fall out for free.
// ---------------------------------------------------------------------------

export type Confidence = "exact" | "high" | "medium" | "low";

export interface SourceEvidence {
  path: string;
  line?: number;
  note?: string;
}

export interface Fact<T> {
  detected?: T;
  override?: T;
  confidence?: Confidence;
  evidence?: SourceEvidence[];
}

export type ComponentRole =
  | "frontend"
  | "backend"
  | "mobile"
  | "desktop"
  | "worker"
  | "library"
  | "infra"
  | "cli"
  | "data"
  | "game"
  | "other";

export const COMPONENT_ROLES: ComponentRole[] = [
  "frontend",
  "backend",
  "mobile",
  "desktop",
  "worker",
  "library",
  "infra",
  "cli",
  "data",
  "game",
  "other",
];

export interface StackItem {
  name: string;
  version?: string;
  evidence?: SourceEvidence;
}

export interface ComponentStack {
  languages?: StackItem[];
  frameworks?: StackItem[];
  libraries?: StackItem[];
  runtime?: StackItem;
  package_manager?: string;
  container?: string;
}

export type CommandPurpose =
  | "install"
  | "dev"
  | "build"
  | "test"
  | "lint"
  | "typecheck"
  | "format"
  | "e2e"
  | "migrate"
  | "buildkit_setup"
  | "image_build"
  | "compose_up"
  | "compose_down"
  | "compose_stop";

export const COMMAND_PURPOSES: CommandPurpose[] = [
  "install",
  "dev",
  "build",
  "test",
  "lint",
  "typecheck",
  "format",
  "e2e",
  "migrate",
  "buildkit_setup",
  "image_build",
  "compose_up",
  "compose_down",
  "compose_stop",
];

/** Purposes that only make sense on a containerised component. */
export const CONTAINER_COMMAND_PURPOSES: CommandPurpose[] = [
  "buildkit_setup",
  "image_build",
  "compose_up",
  "compose_down",
  "compose_stop",
];

export interface ContainerSettings {
  /** The "has containers" switch: shows the container commands. */
  enabled?: boolean;
  registry?: string;
  platforms?: string[];
  /** Image tag; {sha} and {version} are filled in by whoever runs the build. */
  tag_pattern?: string;
  /** Agents run the component's tooling inside its containers, not on the host. */
  container_only?: boolean;
}

export interface ComponentCommand {
  purpose: CommandPurpose;
  command: Fact<string>;
}

/** Read off the working copy (repository.DetectAppIdentity); never typed by a human. */
export interface AppIdentity {
  bundle_id: string;
  package_name: string;
}

/** Read off the working copy (repository.DetectBuildTargets); "" blocks a mobile release. */
export interface BuildTargets {
  xcode_scheme: string;
  gradle_module: string;
}

export interface MobileFacts {
  platform?: string;
  identity: AppIdentity;
  build_targets: BuildTargets;
}

/** nil/absent inherits the repository-level gate setting. */
export interface ComponentGates {
  coverage_enabled?: boolean;
  coverage_threshold?: number;
  mutation_enabled?: boolean;
  mutation_threshold?: number;
  /** Server-owned: the task switching the gate on opened because CI did not
   * measure it. A patch carrying them changes nothing. */
  coverage_ci_task_id?: string;
  mutation_ci_task_id?: string;
}

export type QualityGateKind = "coverage" | "mutation";

/** What switching a gate on did about CI that does not measure it; created
 * is false when an earlier task for the same gate is still open. */
export interface GateCITask {
  gate: QualityGateKind;
  created: boolean;
  /** The languages without a CI step; absent when the task was already open. */
  languages?: string[];
  task_id: string;
  task_key: string;
  task_title: string;
}

export type ComponentStatus = "active" | "dismissed";

export type DeliveryMode = "on_merge" | "dispatch" | "batch" | "none";

export const DELIVERY_MODES: DeliveryMode[] = ["on_merge", "dispatch", "batch", "none"];

export type DeliveryExecutor = "github_actions" | "vercel" | "local" | "store";

export const DELIVERY_EXECUTORS: DeliveryExecutor[] = ["github_actions", "vercel", "local", "store"];

export const DEFAULT_SOAK_MINUTES = 10;
export const MAX_SOAK_MINUTES = 120;
/** domain.MaxErrorRateDeltaLimit (percentage points) and MaxP95DeltaPctLimit (percent). */
export const MAX_ERROR_RATE_DELTA = 100;
export const MAX_P95_DELTA_PCT = 1000;
export const MAX_SMOKE_CHECKS = 20;
export const MAX_SMOKE_LATENCY_MS = 10000;

/** One read-only request sent to production after a deploy — only GET/HEAD
 * exist; a smoke check that could write would be a test against production. */
export interface SmokeCheck {
  method?: string;
  /** Relative to the environment's URL ("/api/health"), or an absolute http(s) URL. */
  path: string;
  /** Absent/0 means any 2xx/3xx. */
  expect_status?: number;
  /** Must appear in the response body, when set. */
  contains?: string;
  /** Shown in results in place of the method+path when set; max 80 chars. */
  name?: string;
  /** Absent means no limit. */
  max_latency_ms?: number;
}

export interface DeliveryVerify {
  /** How long production is watched after the deploy settles before a
   * verdict is asked for. */
  soak_minutes?: number;
  /** How many new runtime error groups are tolerated before the soak stops early. */
  max_new_errors?: number;
  /** How far http.error_ratio may rise across the deploy, in percentage
   * points (≤ 100); absent or 0 leaves it unchecked. */
  max_error_rate_delta?: number;
  /** How far http.latency's p95 may rise across the deploy, in percent
   * (≤ 1000); absent or 0 leaves it unchecked. */
  max_p95_delta_pct?: number;
  smoke?: SmokeCheck[];
}

/** A component's delivery profile: WHAT a merge sets in motion and WHO
 * carries it out. Mirrors server/internal/domain/delivery.go's JSON tags
 * exactly. */
export interface ComponentDelivery {
  mode: DeliveryMode;
  executor?: DeliveryExecutor;
  /** The deploy workflow's file basename ("deploy.yml"). */
  workflow?: string;
  /** Names a batch release's tag; "{version}" is substituted. */
  tag_pattern?: string;
  /** Runs a batch release on this machine; "{version}" is substituted. */
  local_command?: string;
  verify: DeliveryVerify;
  /** Off: a bad release is written up for a human instead of rolled back on its own. */
  auto_rollback: boolean;
}

export interface Component {
  id: string;
  repository_id: string;
  path: string;
  name: Fact<string>;
  role: Fact<ComponentRole>;
  stack: Fact<ComponentStack>;
  commands: ComponentCommand[];
  mobile?: Fact<MobileFacts>;
  docs: RepositoryDocs;
  gates: ComponentGates;
  container?: ContainerSettings;
  /** How a merge of this component reaches production; unconfirmed (no
   * override and detected confidence below high) means nothing deploys it.
   * Optional here, though the server always sends it, so pre-existing
   * Component fixtures elsewhere in the test suite need no update. */
  delivery?: Fact<ComponentDelivery>;
  status: ComponentStatus;
  manually_added: boolean;
  // A later scan (a push, not the first import) found this on its own; the
  // human keeps (reviewed: true) or dismisses it (status: "dismissed").
  needs_review: boolean;
  last_scan_id?: string;
  created_at: string;
  updated_at: string;
}

export type CheckPurpose =
  | "lint"
  | "typecheck"
  | "test"
  | "build"
  | "e2e"
  | "security"
  | "deploy"
  | "release"
  | "other";

export const CHECK_PURPOSES: CheckPurpose[] = [
  "lint",
  "typecheck",
  "test",
  "build",
  "e2e",
  "security",
  "deploy",
  "release",
  "other",
];

export type CheckGate = "required" | "info" | "off";

export const CHECK_GATES: CheckGate[] = ["required", "info", "off"];

/** One argv run without a shell inside `dir` (repo-relative). */
export interface LocalCommand {
  dir: string;
  argv: string[];
}

export interface CheckStep {
  name?: string;
  run?: string;
  uses?: string;
  working_directory?: string;
}

export type CheckSource = "ci" | "manual";
export type ModelStatus = "active" | "dismissed";

// Distinct from DeployEnv ("local"|"stage"|"preprod"|"prod", used by deploy
// targets): this is the CI workflow's own environment label, read off the job.
export type DeployEnvironment = "production" | "staging" | "preview" | "development";

/** One CI job mapped onto the component it verifies. */
export interface ComponentCheck {
  id: string;
  repository_id: string;
  component_id: string;
  source: CheckSource;
  workflow: string;
  workflow_name?: string;
  job_key: string;
  job_name?: string;
  purpose: Fact<CheckPurpose>;
  environment?: DeployEnvironment;
  triggers?: string[];
  path_filters?: string[];
  steps?: CheckStep[];
  local_commands: Fact<LocalCommand[]>;
  gate: Fact<CheckGate>;
  dispatchable: boolean;
  status: ModelStatus;
  missing: boolean;
  // A later scan added this REQUIRED check, which changes what every agent
  // must pass before hand-off; the human acknowledges (reviewed: true) or
  // makes it informative (gate: "info", reviewed: true).
  needs_review: boolean;
  created_at: string;
  updated_at: string;
}

export type ResourceKind =
  | "database"
  | "cache"
  | "queue"
  | "storage"
  | "search"
  | "api"
  | "auth"
  | "email"
  | "payments"
  | "ai"
  | "observability"
  | "other";

export const RESOURCE_KINDS: ResourceKind[] = [
  "database",
  "cache",
  "queue",
  "storage",
  "search",
  "api",
  "auth",
  "email",
  "payments",
  "ai",
  "observability",
  "other",
];

/** A workspace-wide node something connects to; IdentityKey dedupes it. */
export interface SystemResource {
  id: string;
  kind: ResourceKind;
  vendor: string;
  name: string;
  identity_key: string;
  details?: Record<string, string>;
  /** true once a person has renamed it — a later scan no longer overwrites the name. */
  name_locked?: boolean;
  created_at: string;
  updated_at: string;
}

export type LinkProtocol = "http" | "grpc" | "graphql" | "sql" | "redis" | "queue" | "sdk" | "package" | "other";

export const LINK_PROTOCOLS: LinkProtocol[] = [
  "http",
  "grpc",
  "graphql",
  "sql",
  "redis",
  "queue",
  "sdk",
  "package",
  "other",
];

export type LinkStatus = "suggested" | "confirmed" | "dismissed";

export const LINK_STATUSES: LinkStatus[] = ["suggested", "confirmed", "dismissed"];

export type LinkSource = "scan" | "user";

/**
 * One outgoing edge. Exactly one of to_component_id/to_resource_id is set
 * once resolved; an unresolved suggestion has neither and carries `hint`.
 */
export interface ComponentLink {
  id: string;
  repository_id: string;
  from_component_id: string;
  to_component_id?: string;
  to_resource_id?: string;
  protocol: LinkProtocol;
  detail?: string;
  env_vars?: string[];
  evidence?: SourceEvidence[];
  confidence: Confidence;
  reason?: string;
  hint?: string;
  status: LinkStatus;
  source: LinkSource;
  auto_confirmed: boolean;
  signal_key?: string;
  // What an unresolved URL pointed at. When an environment is bound whose URL
  // host/domain equals it, the link is re-matched to that component
  // automatically (auto_confirmed).
  target_host?: string;
  target_port?: number;
  missing: boolean;
  created_at: string;
  updated_at: string;
}

export type ScanTrigger = "import" | "manual" | "push" | "stale" | "migrate";

export type ScanStatus = "queued" | "running" | "succeeded" | "failed";

export type ScanStage =
  | "clone"
  | "inventory"
  | "shape"
  | "components"
  | "stack"
  | "checks"
  | "links"
  | "deploy"
  | "findings"
  | "match";

/** One progress line the add-repository flow streams; summary is a finished
 * sentence of what the stage found. */
export interface ScanEvent {
  stage: ScanStage;
  done: boolean;
  summary?: string;
  at: string;
}

export interface ProjectScan {
  id: string;
  repository_id: string;
  trigger: ScanTrigger;
  status: ScanStatus;
  stage?: ScanStage;
  commit_sha?: string;
  events: ScanEvent[];
  // Never populated by the endpoints the UI calls (scans/latest, /v1/scans/:id) —
  // ScanResult is the parser's internal record, replayed for audit only.
  result?: unknown;
  review_count: number;
  error?: string;
  started_at: string;
  finished_at?: string;
}

export type RepoShape = "single" | "monorepo";

export type ProjectType = "empty" | "single_repo" | "monorepo" | "multi_repo";

export type ReviewKind = "role" | "link" | "environment" | "component" | "check";

/** Points at one medium-confidence value waiting for the human; the UI
 * renders it from the entity in the same payload. */
export interface ReviewItem {
  kind: ReviewKind;
  entity_id: string;
  repository_id: string;
  component_id: string;
  confidence: Confidence;
}

/** Display identity of a component that lives in another repository but is
 * the other end of one of this payload's links. */
export interface LinkedComponent {
  id: string;
  repository_id: string;
  repository_name: string;
  project_ids?: string[];
  path: string;
  name: string;
  role: ComponentRole;
}

/** GET /v1/repositories/:id/model. */
export interface RepositoryModel {
  repository: Repository;
  shape: RepoShape;
  components: Component[];
  checks: ComponentCheck[];
  links: ComponentLink[];
  incoming_links: ComponentLink[];
  resources: SystemResource[];
  linked_components: LinkedComponent[];
  environments: ComponentEnvironment[];
  review: ReviewItem[];
  latest_scan?: ProjectScan;
  /** Code-health findings of every status; absent from a server that predates them. */
  findings?: ComponentFinding[];
}

// Code-health findings (migration 185). Mirrors server/internal/domain/code_finding.go.
export type FindingCategory =
  | "security"
  | "configuration"
  | "logging"
  | "error_handling"
  | "observability"
  | "reliability"
  | "quality";

export const FINDING_CATEGORIES: FindingCategory[] = [
  "security",
  "configuration",
  "logging",
  "error_handling",
  "observability",
  "reliability",
  "quality",
];

export type FindingSeverity = "high" | "medium" | "low";

/** accepted and false_positive are a person's verdict and never reopen on a
 * rescan; resolved is set by a scan that no longer finds the problem. */
export type FindingStatus = "open" | "accepted" | "false_positive" | "resolved";

export interface FindingTask {
  id: string;
  key: string;
  title: string;
  column: string;
}

export interface ComponentFinding {
  id: string;
  repository_id: string;
  /** Absent for a repository-wide finding no component owns. */
  component_id?: string;
  rule: string;
  category: FindingCategory;
  severity: FindingSeverity;
  occurrences: number;
  evidence: SourceEvidence[];
  status: FindingStatus;
  status_reason?: string;
  task_id?: string;
  task?: FindingTask;
  last_scan_id?: string;
  resolved_at?: string;
  created_at: string;
  updated_at: string;
}

export interface FindingPatch {
  status?: Exclude<FindingStatus, "resolved">;
  reason?: string;
}

export interface FindingTaskRequest {
  finding_ids: string[];
  title: string;
  notes?: string;
  task_type?: string;
  priority?: string;
}

export interface FindingTaskResult {
  task: BoardTask;
  findings: ComponentFinding[];
}

export interface ComponentSummary {
  id: string;
  path: string;
  name: string;
  role: ComponentRole;
  role_confidence?: Confidence;
  stack_summary: string;
  checks: number;
  required_checks: number;
}

export interface ScanSummary {
  id: string;
  status: ScanStatus;
  trigger: ScanTrigger;
  started_at: string;
  finished_at?: string;
}

export interface RepositorySummary {
  id: string;
  name: string;
  description: string;
  remote_url?: string;
  project_ids?: string[];
  shape: RepoShape;
  components: ComponentSummary[];
  review_count: number;
  last_scan?: ScanSummary;
  // Filled from stored health only, so the projects page never waits on a
  // cloud provider.
  environments: EnvironmentSummary[];
  git_warning?: string;
  updated_at: string;
}

export interface ProjectRef {
  id: string;
  name: string;
}

export interface ResourceRefView {
  id: string;
  kind: ResourceKind;
  name: string;
}

/** One component that has a non-dismissed link to a workspace resource. */
export interface ResourceUser {
  repository_id: string;
  repository_name: string;
  project_ids: string[];
  component_id: string;
  component_path: string;
}

/** GET /v1/resources' entry: a resource plus who links to it, for the
 * resource picker's "in this repo / project / elsewhere" sections and the
 * link panel's "used by" list. */
export interface WorkspaceResource {
  resource: SystemResource;
  users: ResourceUser[];
  projects: ProjectRef[];
  link_count: number;
}

/**
 * One card on the projects page and the header of the project page.
 * cross_projects/cross_links/shared_resources are empty when the project is
 * independent.
 */
export interface ProjectOverview {
  id: string;
  name: string;
  description: string;
  type: ProjectType;
  repositories: RepositorySummary[];
  review_count: number;
  cross_projects: ProjectRef[];
  cross_links: number;
  shared_resources: ResourceRefView[];
}

/** GET /v1/projects/overview. */
export interface ProjectsOverview {
  projects: ProjectOverview[];
  unassigned: RepositorySummary[];
}

/** GET /v1/projects/:projectId/overview. */
export interface ProjectDetail extends ProjectOverview {
  review: ReviewItem[];
}

// ---- Project model request bodies ----------------------------------------
// Patch bodies read `T | null | undefined`: undefined (key omitted — dropped
// by JSON.stringify) leaves the override untouched, null clears it (revert to
// detected), a value sets it. See the Fact<T> comment above.

export interface ComponentPatch {
  name?: string | null;
  role?: ComponentRole | null;
  commands?: Partial<Record<CommandPurpose, string | null>>;
  gates?: ComponentGates | null;
  docs?: RepositoryDocs | null;
  container?: ContainerSettings;
  /** null clears the override and reverts to the detected profile. */
  delivery?: ComponentDelivery | null;
  /** Languages/frameworks the agents should treat the component as using; null reverts to detected. */
  stack?: ComponentStack | null;
  status?: ComponentStatus;
  /** true acknowledges a component a later scan added (clears needs_review). */
  reviewed?: boolean;
}

export interface NewComponentRequest {
  path: string;
  name?: string;
  role: ComponentRole;
}

export interface CheckPatch {
  purpose?: CheckPurpose | null;
  gate?: CheckGate | null;
  local_commands?: LocalCommand[] | null;
  status?: ModelStatus;
  /** true acknowledges a REQUIRED check a later scan added (clears needs_review). */
  reviewed?: boolean;
}

/** component_id is redundant with the /v1/components/:componentId/checks URL;
 * api.createCheck fills it in so callers never pass it twice. */
export interface NewCheckRequest {
  component_id: string;
  name: string;
  purpose: CheckPurpose;
  local_commands: LocalCommand[];
  gate: CheckGate;
}

/** A resource the human picked or typed; the server turns it into a
 * SystemResource with a user-scoped identity key. */
export interface ResourceRef {
  kind: ResourceKind;
  vendor?: string;
  name: string;
}

export interface LinkPatch {
  status?: LinkStatus;
  to_component_id?: string;
  to_resource_id?: string;
  to_resource?: ResourceRef;
  protocol?: LinkProtocol;
}

export interface NewLinkRequest {
  from_component_id: string;
  to_component_id?: string;
  to_resource?: ResourceRef;
  protocol: LinkProtocol;
  detail?: string;
}

// ---------------------------------------------------------------------------
// Observability data sources, signals and recipes. Mirrors
// server/internal/domain/datasource.go and observability.go's JSON tags.
// ---------------------------------------------------------------------------

export type DataSourceCapability = "metrics" | "logs" | "traces" | "errors" | "crashes" | "rum" | "queues";

export type DataSourceFieldType = "text" | "url" | "secret" | "select" | "headers" | "cloud_account" | "store_credential";

/** One entry of a kind's config form. `show_when` shows the field only while
 * every named field holds the given value; `required` applies only then. A
 * `secret` field (and every `secret`/`headers` type) goes in `secrets`. A
 * `cloud_account` field holds the id of a connected cloud account of
 * `provider`; a `store_credential` field names the workspace's store
 * credential of `provider` (`google_play`, `asc`), and its value is that
 * provider. `default` is what a shown field takes when none is sent.
 * `destination` marks a text field holding the `host[:port]` list a kind
 * connects to (Kafka's `bootstrap_servers`): moving it asks for the stored
 * secrets again, like a URL field's origin. `multiline` marks a value that
 * spans lines (a PEM certificate, a key file), typed in a text area. */
export interface DataSourceField {
  key: string;
  label: string;
  help: string;
  type: DataSourceFieldType;
  required: boolean;
  options: string[];
  placeholder: string;
  show_when: Record<string, string>;
  secret: boolean;
  provider?: CloudProviderKind | StoreCredentialProvider;
  default?: string;
  destination?: boolean;
  multiline?: boolean;
}

export interface DataSourceKindInfo {
  kind: string;
  label: string;
  description: string;
  capabilities: DataSourceCapability[];
  fields: DataSourceField[];
}

export type DataSourceStatus = "ok" | "error" | "unverified";

/** A secret value never round-trips: only its key, in `secrets_set`. */
export interface DataSource {
  id: string;
  kind: string;
  name: string;
  config: Record<string, string>;
  secrets_set: string[];
  status: DataSourceStatus;
  status_detail: string;
  info: { version: string; detail: string };
  verified_at: string | null;
  created_at: string;
  updated_at: string;
  capabilities: DataSourceCapability[];
}

export interface SaveDataSourceRequest {
  kind: string;
  name?: string;
  config: Record<string, string>;
  secrets: Record<string, string>;
}

/** A key given replaces its value, "" removes it, a key left out is kept. */
export interface PatchDataSourceRequest {
  name?: string;
  config?: Record<string, string>;
  secrets?: Record<string, string>;
}

export interface DataSourceRecipeMatch {
  recipe_id: string;
  matched_metric: string;
}

export interface DataSourceDiscovery {
  metrics: string[];
  truncated: boolean;
  recipes: DataSourceRecipeMatch[];
}

export type MetricPoint = [number, number | null];

export interface MetricSeries {
  name: string;
  labels: Record<string, string>;
  points: MetricPoint[];
}

export interface MetricQueryResult {
  series: MetricSeries[];
  warnings: string[];
}

/** from/to are RFC3339; step_seconds 0 lets the server pick (~600 points). */
export interface MetricQueryRequest {
  query: string;
  from: string;
  to: string;
  step_seconds?: number;
}

export type SignalKind = "metric" | "log" | "trace" | "error";

export type SignalAggregation = "rate" | "ratio" | "quantile" | "gauge";

export interface ObservabilitySignal {
  id: string;
  kind: SignalKind;
  unit: string;
  roles: ComponentRole[];
  aggregation: SignalAggregation;
  /** Which way the signal moves when things improve; absent, it is not judged. */
  better?: "higher" | "lower";
}

export interface ObservabilityRecipe {
  id: string;
  source_kind: string;
  /** `resource_kind`: the cloud resource an environment must run on for the
   * recipe to fit; `resource_params`: param → the resource ref field filling it. */
  applies_to: {
    technology: string;
    messaging_system: string;
    resource_kind: string;
    resource_params: Record<string, string>;
    /** The linked store app's platform (`ios`, `android`) the recipe reads. */
    store_platform?: string;
    store_params?: Record<string, string>;
  };
  detect: { metric: string };
  params: string[] | null;
  /** A param's value when a binding leaves it empty (Datadog's `metric_prefix`). */
  defaults?: Record<string, string>;
  signals: Record<string, string>;
  /** Instant per-entity tables by name: `queues` (Queues), `crashes` and
   * `signatures` (Crashes), `endpoints` (Endpoints), `pages`, `referrers`,
   * `countries`, `devices` (Pages). */
  tables?: Partial<Record<string, RecipeTable>>;
  origin: "catalog" | "user";
}

/** A column of a table answer. `unit` is a signal catalog unit
 * (`messages`, `msg/s`, `s`, `count`, …) or "" for a label column. */
export interface TableColumn {
  key: string;
  label: string;
  unit: string;
}

export interface RecipeTable {
  columns: TableColumn[];
  key_labels: string[];
  queries: Record<string, string>;
}

// Signal bindings: which data source (and recipe, or query of its own) feeds
// one signal of one component in one environment.

export type SignalBindingStatus = "confirmed" | "suggested" | "dismissed";

export type SignalBindingSource = "detected" | "human" | "ai";

export interface SignalBinding {
  id: string;
  component_id: string;
  environment: DeployEnvironment;
  signal: string;
  data_source_id: string;
  data_source_name: string;
  data_source_kind: string;
  recipe_id: string;
  params: Record<string, string>;
  query: string;
  status: SignalBindingStatus;
  source: SignalBindingSource;
  rendered_query: string;
  /** Recipe params a suggestion could not fill on its own. */
  needs_params: string[];
  created_at: string;
  updated_at: string;
}

export type ComponentSignalStatus = "bound" | "suggested" | "unbound";

export interface ComponentSignal {
  signal: string;
  kind: SignalKind;
  unit: string;
  golden: boolean;
  status: ComponentSignalStatus;
  binding: SignalBinding | null;
  suggestions: SignalBinding[];
}

/** A data source the detector would read the component through had one of
 * `kind` existed: `POST /v1/data-sources {kind, config}` creates it (a store
 * kind's credential must be saved first), and the next suggest offers
 * `recipe_id` for `signals` with `params`. */
export interface DataSourceOffer {
  kind: string;
  config: Record<string, string>;
  recipe_id: string;
  params: Record<string, string>;
  signals: string[];
  /** The workspace store credential the source reads (`google_play`, `asc`). */
  store_credential?: string;
}

export interface ComponentSignals {
  component_id: string;
  role: ComponentRole;
  environment: DeployEnvironment;
  signals: ComponentSignal[];
  /** Filled by a suggest only; `[]` (or absent) on every other answer. */
  source_offers?: DataSourceOffer[];
}

/** A recipe with its params, or a query of the source's own language. */
export interface SaveSignalBindingRequest {
  data_source_id: string;
  recipe_id?: string;
  params?: Record<string, string>;
  query?: string;
}

/** from/to are RFC3339. */
export interface SignalPreviewRequest extends SaveSignalBindingRequest {
  signal: string;
  from: string;
  to: string;
  step_seconds?: number;
}

export interface SignalPreview {
  rendered_query: string;
  series: MetricSeries[];
  warnings: string[];
}

export interface SignalSeriesError {
  code: string;
  message: string;
}

/** One signal's window. `previous` is the period before, already shifted onto
 * this window's time axis; a quantile signal read from a histogram answers
 * one series per quantile (`p50`, `p75`, `p95`, `p99`). `live`: the bound
 * source reads only the value now (a direct broker kind), so each series is
 * one point however long the window, and `previous` is empty. */
export interface SignalSeries {
  signal: string;
  unit: string;
  bound: boolean;
  live?: boolean;
  series: MetricSeries[];
  previous: MetricSeries[];
  error: SignalSeriesError | null;
  /** Why `previous` is empty although compare was asked; the window's own
   * series still stand. */
  previous_error?: SignalSeriesError | null;
}

export interface ComponentSeries {
  from: string;
  to: string;
  step_seconds: number;
  signals: SignalSeries[];
}

export interface ComponentSeriesQuery {
  env: DeployEnvironment;
  signals: string[];
  from: number;
  to: number;
  stepSeconds?: number;
  compare?: boolean;
}

export interface GoldenSignalValue {
  signal: string;
  unit: string;
  /** False when the signal has no confirmed binding; nulls then mean
   * "unbound", not "no data". Absent from a server older than the flag. */
  bound?: boolean;
  /** The bound source reads only the value now; the spark is one point. */
  live?: boolean;
  value: number | null;
  previous: number | null;
  spark: MetricPoint[];
}

export interface GoldenComponent {
  component_id: string;
  signals: GoldenSignalValue[];
}

export interface OpsGolden {
  generated_at: string;
  components: GoldenComponent[];
}

export interface OpsGoldenQuery {
  env: DeployEnvironment;
  from: number;
  to: number;
  componentIds?: string[];
}

/** `needs_params`, `bad_query`, `unsupported`, `upstream`, `timeout`,
 * `not_found` (the source is gone) or `error`; an unknown code reads as `error`. */
export type QueueTableErrorCode = "needs_params" | "bad_query" | "unsupported" | "upstream" | "timeout" | "not_found" | "error";

/** One table of GET /v1/components/{id}/queues: what one data source holds,
 * right now, for the queues, partitions or consumers a confirmed `queue.*`
 * binding reads. `signal_binding_id` is the first such binding in signal
 * catalog order; `params` the ones the table read with. A failed table has
 * `error` and no rows; the others stand. */
export interface QueueTable {
  signal_binding_id: string;
  /** The naming binding's signal: the one whose editor fixes an `error`. */
  signal?: string;
  data_source_id: string;
  data_source_name: string;
  recipe_id: string;
  /** The recipe's `applies_to.messaging_system`, else the broker kind. */
  messaging_system: string;
  params: Record<string, string>;
  columns: TableColumn[];
  /** The columns that name a row (Kafka `topic`, `partition`); absent when unknown. */
  key_columns?: string[];
  rows: Array<Record<string, string | number | null>>;
  truncated: boolean;
  error: { code: QueueTableErrorCode | string; message: string } | null;
}

/** `read_at`: when the tables were read; an answer the server kept (30 s) is older than the request. */
export interface ComponentQueues {
  component_id: string;
  environment: DeployEnvironment;
  read_at?: string;
  queues: QueueTable[];
}

/** The web tables GET /v1/components/{id}/web reads, one per request. */
export type WebTableName = "pages" | "referrers" | "countries" | "devices";

export const WEB_TABLES: WebTableName[] = ["pages", "referrers", "countries", "devices"];

/** One recipe table a component's confirmed bindings read, as it is now:
 * GET /v1/components/{id}/endpoints (`endpoints`, from `http.*` bindings),
 * …/web (`pages`, `referrers`, `countries` or `devices`, from `web.*`),
 * …/crashes (`crashes`, `signatures`, from `mobile.*` and `errors.issues`).
 * `signal_binding_id` is the first binding, in catalog order, of those that
 * read the table; `params` the ones it read with. A failed table has `error`
 * (as QueueTableErrorCode) and no rows; the others stand. */
export interface ComponentTable {
  signal_binding_id?: string;
  /** The naming binding's signal: the one whose editor fixes an `error`. */
  signal?: string;
  data_source_id: string;
  data_source_name: string;
  recipe_id: string;
  table: string;
  params?: Record<string, string>;
  columns: TableColumn[];
  /** The recipe table's `key_labels`: the columns that name a row. */
  key_columns?: string[];
  rows: Array<Record<string, string | number | null>>;
  truncated: boolean;
  error: { code: QueueTableErrorCode | string; message: string } | null;
}

export interface ComponentTables {
  component_id: string;
  environment: DeployEnvironment;
  read_at?: string;
  tables: ComponentTable[];
}

// Traces, read through a component's confirmed `traces.spans` binding.
// Mirrors server/internal/domain/logs_traces.go's JSON tags.

export type SpanStatus = "unset" | "ok" | "error";

/** One operation of a trace. `attributes` hold the span's own and its
 * resource's, the latter prefixed `resource.`. */
export interface TraceSpan {
  id: string;
  parent_id?: string;
  service: string;
  name: string;
  kind?: string;
  start: string;
  duration_ms: number;
  status: SpanStatus;
  status_message?: string;
  attributes: Record<string, string> | null;
}

/** Every span a source holds for one trace id, by start time. */
export interface Trace {
  id: string;
  spans: TraceSpan[];
  truncated: boolean;
}

/** One row of a trace search; `span_count` is the spans the search matched. */
export interface TraceSummary {
  id: string;
  root_service: string;
  root_name: string;
  start: string;
  duration_ms: number;
  span_count: number;
  error: boolean;
}

/** `bound: false` → no confirmed traces.spans binding; `error` is why the
 * binding could not be read (as a series `error.code`), with no traces. */
export interface ComponentTraces {
  component_id: string;
  environment: DeployEnvironment;
  bound: boolean;
  data_source_id: string | null;
  traces: TraceSummary[];
  error: SignalSeriesError | null;
}

export interface TraceView {
  trace: Trace;
  component_id: string;
  data_source_id: string;
}

/** since/until unix ms; at most 7 days apart. `limit` 1–100 (default 20). */
export interface ComponentTracesQuery {
  env: DeployEnvironment;
  since?: number;
  until?: number;
  minDurationMs?: number;
  limit?: number;
}

export const OPS_TRACES_MAX_WINDOW_MS = 7 * 24 * 3_600_000;

export const OPS_TRACES_MAX_LIMIT = 100;

// ---------------------------------------------------------------------------
// Alert rules (migration 189): a condition over one of a component's signals,
// or over a data source query of its own, that the server evaluates on a
// schedule. Mirrors server/internal/domain/alert_rule.go's JSON tags.
// ---------------------------------------------------------------------------

/** `gt`/`lt` compare the value with the threshold in the signal's unit;
 * `change_pct_*` the change against one window earlier, in percent;
 * `rising` holds while the value is above the threshold and higher than one
 * window earlier; `no_data` while the rule reads nothing (no threshold). */
export type AlertRuleOp = "gt" | "lt" | "change_pct_gt" | "change_pct_lt" | "rising" | "no_data";

export const ALERT_RULE_OPS: AlertRuleOp[] = ["gt", "lt", "change_pct_gt", "change_pct_lt", "rising", "no_data"];

export type AlertRuleState = "ok" | "pending" | "firing" | "no_data";

export const ALERT_RULE_STATES: AlertRuleState[] = ["firing", "pending", "no_data", "ok"];

/** alerting: past this many failed reads in a row a rule's read counts as no data. */
export const ALERT_READ_FAILURES_AS_NO_DATA = 10;

/** domain.NotificationChannelKind: only `desktop` delivers in v1; the rest are
 * reserved names the server already accepts. */
export type AlertChannelKind = "desktop" | "in_app" | "ios_push" | "slack" | "email" | "webhook";

export const ALERT_CHANNEL_KINDS: AlertChannelKind[] = ["desktop", "in_app", "ios_push", "slack", "email", "webhook"];

/** What a new rule starts with until GET /v1/notification-channels answers. */
export const ALERT_CHANNELS_AVAILABLE: AlertChannelKind[] = ["desktop"];

/** GET /v1/notification-channels: every channel kind and whether it delivers here. */
export interface NotificationChannelInfo {
  kind: string;
  available: boolean;
}

export interface AlertRuleCondition {
  op: AlertRuleOp;
  threshold: number;
  /** How long the condition has to hold before the rule fires; 0 fires at once. */
  for_seconds: number;
  /** The span each evaluation reads (and a change is measured over). */
  window_seconds: number;
}

export interface AlertRule {
  id: string;
  name: string;
  component_id: string;
  environment: DeployEnvironment;
  /** A catalog signal read through the environment's confirmed binding;
   * empty with a custom query on `data_source_id`. Never both. */
  signal: string;
  data_source_id?: string | null;
  query?: string;
  condition: AlertRuleCondition;
  severity: IncidentSeverity;
  channels: AlertChannelKind[];
  open_incident: boolean;
  enabled: boolean;
  state: AlertRuleState;
  state_since: string;
  last_value?: number | null;
  last_evaluated_at?: string | null;
  /** Evaluations in a row whose read failed for a reason that says nothing
   * about the value, and the last such failure: the rule holds its state
   * through them, and past `ALERT_READ_FAILURES_AS_NO_DATA` reads as no data. */
  error_count?: number;
  last_error?: string;
  /** `ai`: proposed by the release engineer's signal job, saved disabled. */
  created_by?: "human" | "ai";
  created_at: string;
  updated_at: string;
}

export type AlertRuleInput = Pick<
  AlertRule,
  "name" | "component_id" | "environment" | "signal" | "data_source_id" | "query" | "condition" | "severity" | "channels" | "open_incident" | "enabled"
>;

/** A rule POST /v1/alert-rules/suggest proposes: never saved, so no id or state yet. */
export type AlertRuleSuggestion = AlertRuleInput & Partial<Pick<AlertRule, "state" | "created_at" | "updated_at">>;

/** One state change; `incident_id` is the issue its firing opened or its
 * recovery resolved. */
export interface AlertRuleEvent {
  at: string;
  from_state: AlertRuleState;
  to_state: AlertRuleState;
  value?: number | null;
  incident_id?: string | null;
}

export interface AlertBacktestRequest extends AlertRuleInput {
  /** 1–14. */
  days: number;
}

export interface AlertBacktestFire {
  start: string;
  /** Absent while the condition still held at the end of the span. */
  end?: string | null;
  peak?: number | null;
}

export interface AlertBacktest {
  fires: AlertBacktestFire[];
  series: Array<{ name: string; points: MetricPoint[] }>;
  step_seconds: number;
}

// ---------------------------------------------------------------------------
// Error definitions and AI suggestions (migration 191): what one kind of
// runtime error means and what it sets off, the release engineer's
// suggestion jobs, and a component's observability readiness. Mirrors
// server/internal/domain/error_definition.go, ai_job.go and
// observability_readiness.go.
// ---------------------------------------------------------------------------

export type ErrorCategory = "bug" | "expected" | "dependency" | "infrastructure" | "user_error";

export const ERROR_CATEGORIES: ErrorCategory[] = ["bug", "expected", "dependency", "infrastructure", "user_error"];

/** `ignore` hides matching groups from the Errors inbox; `alert`/`incident`
 * open an issue past the threshold; `task` opens one board task per group. */
export type ErrorAction = "none" | "ignore" | "alert" | "incident" | "task";

export const ERROR_ACTIONS: ErrorAction[] = ["none", "ignore", "alert", "incident", "task"];

export type ErrorDefinitionSource = "human" | "ai" | "code";

export type ErrorDefinitionStatus = "active" | "suggested" | "dismissed";

export const ERROR_DEFINITION_STATUSES: ErrorDefinitionStatus[] = ["active", "suggested", "dismissed"];

/** Every field that is set must hold. `message_regex` is RE2. */
export interface ErrorMatch {
  fingerprint?: string;
  message_regex?: string;
  exception_type?: string;
  /** `METHOD /path`; a trailing `*`, a `*`, `:id` or `{id}` segment are wildcards. */
  endpoint?: string;
  status?: number;
  attributes?: Record<string, string>;
}

export interface ErrorAlertThreshold {
  count: number;
  window_seconds: number;
}

export interface ErrorDefinition {
  id: string;
  repository_id: string;
  /** null covers every component of the repository. */
  component_id: string | null;
  name: string;
  match: ErrorMatch;
  category: ErrorCategory;
  severity: IncidentSeverity;
  action: ErrorAction;
  alert_threshold: ErrorAlertThreshold | null;
  source: ErrorDefinitionSource;
  status: ErrorDefinitionStatus;
  rationale: string;
  evidence: string[] | null;
  task_id: string | null;
  firing_since: string | null;
  created_at: string;
  updated_at: string;
}

/** POST takes `repository_id` and `name`, `match`, `category`; PATCH any of
 * them (absent keeps; `component_id: ""` makes it repository-wide,
 * `alert_threshold: null` clears it). */
export interface ErrorDefinitionInput {
  repository_id?: string;
  component_id?: string;
  name?: string;
  match?: ErrorMatch;
  category?: ErrorCategory;
  severity?: IncidentSeverity;
  action?: ErrorAction;
  alert_threshold?: ErrorAlertThreshold | null;
  rationale?: string;
  evidence?: string[];
}

/** The active definition an error group matches, as the inbox shows it. */
export type ErrorDefinitionRef = Pick<ErrorDefinition, "id" | "name" | "category" | "severity" | "action">;

export type AIJobKind = "define_errors" | "error_catalog" | "map_signals";

export type AIJobStatus = "running" | "done" | "failed";

export interface AIJobItem {
  kind: "error_definition" | "signal_binding" | "alert_rule";
  id: string;
  name: string;
  rationale?: string;
}

/** One chat turn with the release engineer; `created` lists only what was newly stored. */
export interface AIJob {
  id: string;
  kind: AIJobKind;
  repository_id: string;
  component_id: string | null;
  environment: DeployEnvironment;
  status: AIJobStatus;
  session_id: string | null;
  result_summary: string;
  error: string;
  created: AIJobItem[] | null;
  created_at: string;
  /** When it took a slot; null while it waits for one. */
  started_at?: string | null;
  updated_at: string;
  finished_at: string | null;
}

/** A running job of the same kind and scope is answered instead of a new one. */
export interface AIJobStarted {
  job_id: string;
  job: AIJob;
}

export type ErrorSuggestMode = "errors" | "code";

export interface ErrorSuggestRequest {
  repository_id: string;
  component_id?: string;
  environment?: DeployEnvironment;
  mode?: ErrorSuggestMode;
}

/** The error-definition and AI-job routes' coded refusals: 409 when no
 * enabled agent holds the release (to instrument, developer) role for the component's area, 503 when
 * the server has no chat sessions or no board. */
export type AIJobRefusal = "no_release_engineer" | "no_developer" | "unavailable";

export function aiJobRefusal(e: unknown): AIJobRefusal | null {
  if (!(e instanceof ApiError)) return null;
  if (e.status === 409 && e.type === "no_release_engineer") return "no_release_engineer";
  if (e.status === 409 && e.type === "no_developer") return "no_developer";
  if (e.status === 503 && e.type === "unavailable") return "unavailable";
  return null;
}

/** Accept/dismiss of a definition that is not a suggestion. */
export function isNotSuggestedError(e: unknown): boolean {
  return e instanceof ApiError && e.status === 409 && e.type === "not_suggested";
}

/** The repository already holds as many active and suggested definitions as it may (200). */
export function isTooManyDefinitionsError(e: unknown): boolean {
  return e instanceof ApiError && e.status === 409 && e.type === "too_many_definitions";
}

export type ObservabilityGoal = "metrics" | "traces" | "logs" | "rum" | "crash" | "queues";

export const OBSERVABILITY_GOALS: ObservabilityGoal[] = ["metrics", "traces", "logs", "rum", "crash", "queues"];

export type ObservabilityTarget = "own_cloud" | "self_hosted" | "otlp_endpoint";

export const OBSERVABILITY_TARGETS: ObservabilityTarget[] = ["own_cloud", "self_hosted", "otlp_endpoint"];

export type ObservabilityInstrumentation =
  | "otel"
  | "sentry"
  | "datadog"
  | "prometheus"
  | "posthog"
  | "crashlytics"
  | "newrelic"
  | "web_vitals";

export const OBSERVABILITY_INSTRUMENTATION: ObservabilityInstrumentation[] = [
  "otel",
  "sentry",
  "datadog",
  "prometheus",
  "posthog",
  "crashlytics",
  "newrelic",
  "web_vitals",
];

/** A gap the readiness read found; the UI words the code. */
export type ReadinessCode =
  | "golden_unbound"
  | "golden_partly_unbound"
  | "no_tracing_sdk"
  | "no_log_source"
  | "no_rum"
  | "no_crash_sdk"
  | "queues_unbound"
  | "analytics_not_enabled";

/** Whether a hosting provider that must be told to measure a project (Vercel's
 * Web Analytics and Speed Insights) is doing so. */
export type AnalyticsState = "enabled" | "not_enabled" | "unknown";

export interface CloudAnalytics {
  web_analytics: AnalyticsState;
  speed_insights: AnalyticsState;
}

export interface ObservabilityReadiness {
  component_id: string;
  environment: DeployEnvironment;
  role: ComponentRole;
  /** The cloud of the environment's confirmed, bound binding; "" without one. */
  provider: CloudProviderKind | "";
  /** Set for a Vercel environment, whose Web Analytics and Speed Insights are
   * switched on per project; null for a provider that does not say. */
  analytics?: CloudAnalytics | null;
  signals: Array<{ signal: string; status: ComponentSignalStatus; golden: boolean }> | null;
  instrumentation: Partial<Record<ObservabilityInstrumentation, boolean>>;
  suggestions: Array<{ goal: ObservabilityGoal; code: ReadinessCode | string }> | null;
}

export type ConventionStatus = "conformant" | "nonconformant" | "unknown" | "no_data" | "not_applicable";

/** What the connected data sources returned for a component, judged against
 * the OpenTelemetry convention (docs/otel-conventions.md). */
export interface ComponentConformance {
  version: number;
  /** The version the data declares; null when it declares none. */
  version_found: number | null;
  status: ConventionStatus;
  conformant: boolean;
  outdated: boolean;
  /** Required names only, in each. */
  missing: string[];
  invalid: string[];
  unknown: string[];
  bound_signals: string[];
  /** Unbound signals conformant data can feed. */
  bindable: string[];
}

export interface EnableObservabilityRequest {
  environment?: DeployEnvironment;
  goals: ObservabilityGoal[];
  target: ObservabilityTarget;
  /** http/https; required with `otlp_endpoint`, refused otherwise. */
  otlp_endpoint?: string;
}

export interface EnableObservabilityResult {
  task_id: string;
  task_key: string;
}

function envQuery(env: DeployEnvironment): string {
  return `?env=${encodeURIComponent(env)}`;
}

// The server gives a source up to 45s to answer a discover or a query; the
// 20s read deadline would cut a slow but working source off first. Writes
// (verify, query) already get WRITE_TIMEOUT_MS.
const DATA_SOURCE_UPSTREAM_TIMEOUT_MS = 60_000;

// A series read answers within the server's overall budget (about 30 s), a
// golden read within about 25 s; signals it could not read by then come back
// with an error or nulls. The client waits longer than that so a healthy
// answer is never cut off on this side.
const OPS_SIGNALS_TIMEOUT_MS = 45_000;

/** The data source endpoints' 400: which request key failed, and why
 * (required, invalid, not_permitted, unknown_field, invalid_option, too_long). */
export function dataSourceFieldErrors(e: unknown): Record<string, string> | null {
  return e instanceof ApiError && e.status === 400 && e.fields ? e.fields : null;
}

// ---------------------------------------------------------------------------
// Cloud & runtime (Phase 2): connected provider accounts, the resources they
// can see, and per-component-environment deployments/logs/errors read
// through them. Mirrors server/internal/domain/cloud.go's JSON tags exactly.
// ---------------------------------------------------------------------------

export type CloudProviderKind = "vercel" | "gcp" | "aws";

export const CLOUD_PROVIDERS: CloudProviderKind[] = ["vercel", "gcp", "aws"];

export type CloudAccountStatus = "ok" | "error" | "unverified";

/** One connected provider login. The credential itself never round-trips;
 * `meta` carries the non-secret identity the provider reported (team,
 * project id, account id, region, client email). */
export interface CloudAccount {
  id: string;
  provider: CloudProviderKind;
  label: string;
  meta: Record<string, string>;
  status: CloudAccountStatus;
  status_detail?: string;
  verified_at?: string;
  created_at: string;
  updated_at: string;
}

/** fields: vercel {token, team_id?} · gcp {service_account_json} · aws
 * {access_key_id, secret_access_key, session_token?, region}. */
export interface SaveCloudAccountRequest {
  provider: CloudProviderKind;
  label?: string;
  fields: Record<string, string>;
}

export type CloudResourceKind =
  | "vercel_project"
  | "cloud_run_service"
  | "cloud_run_job"
  | "app_engine_service"
  | "cloud_function"
  | "gke_workload"
  | "ecs_service"
  | "lambda_function"
  | "app_runner_service";

/** One deployable thing inside an account. `id` is the provider-native
 * identifier (prj_…, a Cloud Run resource name, an ARN). */
export interface CloudResourceRef {
  kind: CloudResourceKind;
  id: string;
  name: string;
  region?: string;
  extra?: Record<string, string>;
}

/** One row of an account's resource listing. */
export interface CloudResource {
  account_id: string;
  provider: CloudProviderKind;
  ref: CloudResourceRef;
  url?: string;
  domains?: string[];
  labels?: Record<string, string>;
}

export type CloudResourceStatus = "healthy" | "deploying" | "degraded" | "failed" | "unknown";

export interface KeyValue {
  label: string;
  value: string;
}

export interface CloudResourceDetail extends CloudResource {
  status: CloudResourceStatus;
  status_detail?: string;
  revision?: string;
  console_url?: string;
  latest_deployment?: CloudDeployment;
  facts?: KeyValue[];
}

export type CloudDeploymentStatus = "ready" | "building" | "error" | "canceled" | "unknown";

/** How a deploy target's environment variable gets its value (server domain.EnvVarKind). */
export type EnvVarKind = "value" | "generated" | "human_secret" | "human_bcrypt" | "optional";

/** What a variable still needs: nothing, TaskTrooper itself, a human's value, or a human's classification. */
export type EnvVarAction = "none" | "auto" | "human" | "classify";

/**
 * One variable of a component's production target. Never carries a secret:
 * value is set only for the value kind, which is not one by definition.
 */
export interface EnvVarView {
  name: string;
  /** Absent for a variable only an env example file names — a human classifies it. */
  kind?: EnvVarKind;
  value?: string;
  description?: string;
  source?: "agent" | "human";
  example_value?: string;
  example_path?: string;
  production: boolean;
  preview: boolean;
  action: EnvVarAction;
}

export interface EnvCapabilities {
  targets: DeployEnvironment[];
  /** A write starts a deployment by itself; there is nothing to redeploy. */
  writes_roll_out: boolean;
  /** The provider config is re-rendered from a repository file on every deploy (ECS task definition). */
  overwritten_on_deploy: boolean;
}

export interface ComponentEnvStatus {
  component_id: string;
  component_name: string;
  environment_id: string;
  provider: CloudProviderKind;
  resource_name?: string;
  capabilities: EnvCapabilities;
  vars: EnvVarView[];
  /** The provider could not be read; vars still lists the requirements. */
  error?: string;
  /** "cloud_auth": the provider refused the connected account's credential — fix the account, not the variables. */
  error_code?: "cloud_auth";
  /** The cloud account this target reads through, for reconnecting it. */
  account_id?: string;
}

/** One variable a human sets: kind classifies it; value is the literal, the secret, or the password to hash. */
export interface EnvInput {
  name: string;
  kind?: EnvVarKind;
  value?: string;
  /** Replace a generated secret with a new random one. */
  regenerate?: boolean;
}

export interface CloudDeployment {
  id: string;
  status: CloudDeploymentStatus;
  environment?: DeployEnvironment;
  commit_sha?: string;
  commit_message?: string;
  branch?: string;
  url?: string;
  creator?: string;
  created_at: string;
  ready_at?: string;
  inspect_url?: string;
  /** Set on a Vercel preview deployment — the PR it was built for. */
  pr_number?: number;
  /** The stable `<project>-git-<branch>-<scope>.vercel.app` address, unlike
   * `url`'s per-commit one. */
  branch_url?: string;
}

export type LogSeverity = "debug" | "info" | "warning" | "error" | "critical";

export const LOG_SEVERITIES: LogSeverity[] = ["debug", "info", "warning", "error", "critical"];

export interface RuntimeLogQuery {
  since?: string;
  until?: string;
  min_severity?: LogSeverity;
  text?: string;
  limit?: number;
  cursor?: string;
}

export interface RuntimeLogEntry {
  timestamp: string;
  severity: LogSeverity;
  message: string;
  source?: string;
  method?: string;
  path?: string;
  status_code?: number;
  trace_id?: string;
  fields?: Record<string, string>;
}

export interface RuntimeLogPage {
  entries: RuntimeLogEntry[];
  next_cursor?: string;
  /** The provider capped the window; the list is not complete. */
  truncated?: boolean;
}

/** One recurring error. Providers with native grouping (GCP Error Reporting)
 * fill it directly; otherwise error-level log lines are grouped by a
 * normalised message fingerprint. */
export interface RuntimeErrorGroup {
  fingerprint: string;
  message: string;
  count: number;
  first_seen: string;
  last_seen: string;
  sample?: string;
  source?: string;
  /** The group's first occurrence falls inside the queried window — "started
   * with this deploy". */
  new: boolean;
  external_url?: string;
}

// ---------------------------------------------------------------------------
// Operations console: the Errors inbox and the Logs explorer, one fan-out over
// every confirmed, bound environment of one kind. Mirrors
// server/internal/domain/opsquery.go's JSON tags.
// ---------------------------------------------------------------------------

export type OpsUnavailableCode = "not_connected" | "cloud_auth" | "provider_error" | "timeout";

/** One environment the fan-out could not read; the rest of the answer stands.
 * A read through a component's data source binding names that source, with
 * the zero `environment_id`. */
export interface OpsUnavailable {
  component_id: string;
  environment_id: string;
  data_source_id?: string | null;
  code: OpsUnavailableCode;
  message: string;
}

/** A group read through a component's binding, for POST
 * /v1/components/{id}/errors/task: the source it was read from, and the
 * console's environment (`production` when absent). */
export interface BoundErrorGroup extends RuntimeErrorGroup {
  data_source_id: string;
  environment?: DeployEnvironment;
}

/** The environment id a binding-read row carries: it belongs to no environment. */
export const ZERO_UUID = "00000000-0000-0000-0000-000000000000";

/** A group read through a component's `errors.issues` binding carries its
 * `data_source_id`, the zero `environment_id` and the source's kind as
 * `provider` (`sentry`). */
export interface OpsErrorGroup extends RuntimeErrorGroup {
  component_id: string;
  repository_id: string;
  environment_id: string;
  data_source_id?: string | null;
  provider: CloudProviderKind | string;
  /** The active error definition the group matches; absent from an older server. */
  definition?: ErrorDefinitionRef | null;
}

/** `truncated`: more environments matched than one call reads (50).
 * `ignored_count`: groups an `ignore` definition left out, present only when non-zero. */
export interface OpsErrors {
  groups: OpsErrorGroup[];
  unavailable: OpsUnavailable[];
  truncated: boolean;
  ignored_count?: number;
}

/** An entry read through a `logs.lines` binding carries `data_source_id` and the zero `environment_id`. */
export interface OpsLogEntry extends RuntimeLogEntry {
  component_id: string;
  environment_id: string;
  data_source_id?: string | null;
}

/** `truncated`: the window holds more than was returned. */
export interface OpsLogs {
  entries: OpsLogEntry[];
  unavailable: OpsUnavailable[];
  truncated: boolean;
}

export interface OpsErrorsQuery {
  env?: DeployEnvironment;
  /** RFC3339; the server defaults to 24 h ago and clamps to 30 days back. */
  since?: string;
  componentIds?: string[];
  /** Also the groups an `ignore` definition hides. */
  includeIgnored?: boolean;
}

export interface OpsLogsQuery {
  env?: DeployEnvironment;
  since?: string;
  /** Inclusive and kept at full precision: pass a returned `timestamp` as is. */
  until?: string;
  componentIds?: string[];
  minSeverity?: LogSeverity;
  text?: string;
  limit?: number;
}

export const OPS_ERRORS_MAX_WINDOW_MS = 30 * 24 * 3_600_000;

/** The longest window GET /v1/operations/golden reads (signals.MaxGoldenWindow). */
export const OPS_GOLDEN_MAX_WINDOW_MS = 30 * 24 * 3_600_000;

export const OPS_LOGS_MAX_ENVIRONMENTS = 10;

// The server reads at most 4 environments at once and gives each 20 s, so a
// wide fan-out outlives the 20 s read deadline.
const OPS_ERRORS_TIMEOUT_MS = 120_000;
const OPS_LOGS_TIMEOUT_MS = 75_000;

function opsQueryString(params: Array<[string, string | undefined]>, componentIds?: string[]): string {
  const qs = new URLSearchParams();
  for (const [key, value] of params) if (value) qs.set(key, value);
  const ids = [...new Set((componentIds ?? []).map((id) => id.trim()).filter(Boolean))];
  if (ids.length > 0) qs.set("component_id", ids.join(","));
  const out = qs.toString();
  return out ? `?${out}` : "";
}

export interface OpsTooManyEnvironments {
  matched: number;
  max: number;
}

/** The Logs explorer matched more environments than it reads at once with no
 * component picked; the UI asks for entities. */
export function opsTooManyEnvironments(e: unknown): OpsTooManyEnvironments | null {
  if (!(e instanceof ApiError) || e.status !== 400 || e.type !== "too_many_environments") return null;
  const matched = Number(e.details?.matched);
  const max = Number(e.details?.max_environments);
  return {
    matched: Number.isFinite(matched) ? matched : 0,
    max: Number.isFinite(max) && max > 0 ? max : OPS_LOGS_MAX_ENVIRONMENTS,
  };
}

/**
 * Binds one component's environment to where it runs. Provider "" with only
 * url/health_url is a custom environment the platform can probe but not read
 * logs from.
 */
export interface ComponentEnvironment {
  id: string;
  repository_id: string;
  component_id: string;
  environment: DeployEnvironment;
  provider?: CloudProviderKind;
  account_id?: string;
  resource?: CloudResourceRef;
  url?: string;
  health_url?: string;
  status: LinkStatus;
  source: LinkSource;
  confidence: Confidence;
  reason?: string;
  /** The matcher bound this from an exact signal (a unique service name, a
   * project id) without asking. */
  auto_confirmed: boolean;
  /** The resources an ambiguous signal could mean; the human picks one. Empty
   * once confirmed. */
  candidates?: CloudResource[];
  signal_key?: string;
  /** The last background probe's summary; absent until one ran. */
  health?: EnvironmentHealth;
  /** True for a PREVIEW environment on a provider (Vercel) that builds one
   * deployment per PR/branch rather than one stable production URL — the
   * environment row has no single `url` of its own to show. */
  per_branch?: boolean;
  created_at: string;
  updated_at: string;
}

export interface SaveEnvironmentRequest {
  account_id?: string;
  resource?: CloudResourceRef;
  url?: string;
  health_url?: string;
}

/** Choosing one of `ComponentEnvironment.candidates` sends its account_id +
 * resource.ref alongside status "confirmed". */
export interface EnvironmentPatch {
  status?: "confirmed" | "dismissed" | "suggested";
  account_id?: string;
  resource?: CloudResourceRef;
}

/** GET …/environments/:envId/overview — the live picture the Deploy &
 * Runtime tab opens on. */
export type EnvironmentUnavailableCode = "not_connected" | "cloud_auth" | "provider_error";

export type PreviewAccessMode = "none" | "vercel_authentication" | "password" | "vercel_authentication_and_password";

/** A per-branch environment's Vercel Deployment Protection state — read on
 * `overview` since it governs whether an agent can even open the preview. */
export interface PreviewAccess {
  protected: boolean;
  mode: PreviewAccessMode;
  /** A "Protection Bypass for Automation" secret exists on the Vercel project
   * — without it, a protected preview 401s every automated request. */
  bypass_configured: boolean;
}

export interface EnvironmentRuntime {
  environment: ComponentEnvironment;
  detail?: CloudResourceDetail;
  deployments: CloudDeployment[];
  errors: RuntimeErrorGroup[];
  unavailable?: string;
  /** Why `unavailable` is set, so the UI can act on it instead of pattern
   * matching the message text. */
  unavailable_code?: EnvironmentUnavailableCode;
  /** Set for a `per_branch` environment. */
  preview_access?: PreviewAccess;
  /** False when the provider has no error-tracking surface for this
   * environment (e.g. a Vercel preview) — absent/true keeps today's Errors tab. */
  errors_supported?: boolean;
}

export type TaskPreviewStatus = "queued" | "building" | "ready" | "error" | "canceled" | "none";

/** GET /v1/repositories/:id/tasks/:taskId/previews — one component's preview
 * deployment for this task's branch. `status: "none"` means the branch has
 * no deployment yet on that component's per-branch environment. */
export interface TaskPreview {
  component_id: string;
  component_name: string;
  environment_id: string;
  provider: string;
  status: TaskPreviewStatus;
  url: string;
  branch_url: string;
  pr_number: number;
  commit_sha: string;
  created_at: string;
  ready_at?: string;
  inspect_url: string;
  protected: boolean;
  bypass_configured: boolean;
}

/** Refreshed by a background sweep so list views never call a provider on
 * load. */
export interface EnvironmentHealth {
  status: CloudResourceStatus;
  error_count_24h: number;
  last_deploy_at?: string;
  checked_at: string;
  detail?: string;
}

/** RepositorySummary.environments[] — cheap, from stored health only. */
export interface EnvironmentSummary {
  id: string;
  component_id: string;
  environment: DeployEnvironment;
  provider?: CloudProviderKind;
  resource_name?: string;
  url?: string;
  status: LinkStatus;
  health?: CloudResourceStatus;
  error_count_24h: number;
}

// ---------------------------------------------------------------------------
// Releases: one shipment of one component — the merges it
// carries, how it was deployed, what production looked like afterwards, and
// the verdict. A task reaches `released` only through its release's verdict,
// never through a deploy job's colour alone. Mirrors
// server/internal/domain/release.go and deploy_watch.go's JSON tags exactly.
// ---------------------------------------------------------------------------

export type ReleaseStatus =
  | "draft"
  | "pending"
  | "deploying"
  | "verifying"
  | "awaiting_verdict"
  | "rolling_back"
  | "released"
  | "rolled_back"
  | "failed"
  | "superseded";

/** Who performed a release action; an agent is refused what only a human may
 * confirm (a rollback with auto_rollback off). */
export type ReleaseActor = "agent" | "human" | "system";

export interface ReleaseTaskRef {
  id: string;
  key?: string;
  title?: string;
  task_type?: TaskType;
  column?: TaskColumn;
  merge_commit_sha?: string;
  /** The task's own before-deploy checklist, frozen onto the release the same way. */
  before_deploy?: string;
  /** Whether a human confirmed before_deploy's steps. */
  before_deploy_confirmed?: boolean;
}

export interface HealthSample {
  at: string;
  status?: number;
  ok: boolean;
  latency_ms?: number;
  error?: string;
}

export interface SmokeResult {
  check: SmokeCheck;
  url: string;
  at: string;
  status?: number;
  ok: boolean;
  latency_ms?: number;
  error?: string;
}

/** Nothing persisted — a draft run of the smoke checks against the
 * component's production URL, so an edit can be tried before it's saved. */
export interface SmokeTestResponse {
  base_url: string;
  results: SmokeResult[];
}

export type SmokeGenerationStatus = "running" | "done" | "failed" | "cancelled";

/**
 * A release-engineer agent's async run to draft smoke checks from the repo's
 * code — the server validates, dedupes against `existing` and test-runs
 * whatever the agent proposes before this ever reaches `done`. `results[i]`
 * belongs to `checks[i]`; both arrays are never null. A `done` job can still
 * have zero checks, with `error` explaining why.
 */
export interface SmokeGenerationJob {
  job_id: string;
  component_id: string;
  status: SmokeGenerationStatus;
  agent_name: string;
  started_at: string;
  finished_at?: string;
  checks: SmokeCheck[];
  results: SmokeResult[];
  base_url: string;
  dropped: number;
  error: string;
}

/** The evidence gathered while a release was verified. */
export interface ReleaseChecks {
  /** The bound production environment the runtime reads came from; absent
   * when the component has none (health/smoke only). */
  environment_id?: string;
  base_url?: string;
  health_url?: string;
  health?: HealthSample[];
  smoke?: SmokeResult[];
  /** Runtime error groups whose first occurrence is after the deploy settled. */
  new_errors?: RuntimeErrorGroup[];
  /** Gaps the verifier hit ("no health URL", "logs not readable"), so a
   * clean result is never mistaken for a checked one. */
  notes?: string[];
  /** Why the soak ended before its window did. */
  early_stop?: string;
  /** What the soak read from the deploy impact against the profile's impact
   * thresholds; present only when the profile sets one. */
  impact?: ReleaseImpactCheck;
}

/** One signal the soak held to a threshold: `max_delta` (percentage points)
 * or `max_delta_pct` (percent) when it had one, `breached` past it. */
export interface ReleaseImpactCheckSignal {
  signal: string;
  before: number | null;
  after: number | null;
  delta?: number | null;
  delta_pct?: number | null;
  verdict: ImpactVerdict;
  max_delta?: number | null;
  max_delta_pct?: number | null;
  breached?: boolean;
  /** The after-window is still too short or too sparse to hold it to the threshold. */
  settling?: boolean;
}

export interface ReleaseImpactCheck {
  checked_at: string;
  pending: boolean;
  verdict: ImpactVerdict;
  signals: ReleaseImpactCheckSignal[];
  /** Thresholds (`max_error_rate_delta`, `max_p95_delta_pct`) the soak did
   * not judge: the signal was not bound or not readable, or still settling
   * when the soak ended. */
  unchecked?: string[];
}

export type ImpactVerdict = "improved" | "neutral" | "worse" | "unknown";

/** One bound golden signal across a deploy: window means (the p95 of a
 * quantile signal). `delta` is in the signal's unit (percentage points for a
 * ratio); `delta_pct` is null when `before` is 0. */
export interface ReleaseImpactSignal {
  signal: string;
  unit: string;
  before: number | null;
  after: number | null;
  /** The same after-window a day earlier. */
  baseline: number | null;
  delta: number | null;
  delta_pct: number | null;
  higher_is_better: boolean;
  verdict: ImpactVerdict;
}

/** GET /v1/releases/{id}/impact: the window on each side of the deploy
 * (`deployed_at`, else `finished_at` for a release that never deployed on
 * its own; neither leaves it null and unknown). */
export interface ReleaseImpact {
  release_id: string;
  component_id: string | null;
  environment: DeployEnvironment;
  deployed_at: string | null;
  window_minutes: number;
  /** The window after the deploy has not closed yet: the part that has passed. */
  pending: boolean;
  verdict: ImpactVerdict;
  computed_at: string;
  signals: ReleaseImpactSignal[];
}

export type RollbackReason = "deploy_failed" | "verify_failed" | "health_incident" | "manual";

export const ROLLBACK_REASONS: RollbackReason[] = ["deploy_failed", "verify_failed", "health_incident", "manual"];

/** HOW a release was undone: redeploying the previous good release
 * (dispatch), a pushed revert that redeploys on merge (on_merge), or the
 * provider itself serving the earlier deployment again (on_merge on Vercel /
 * Cloud Run, before the revert lands). */
export type RollbackMechanism = "workflow_dispatch" | "revert_push" | "provider_rollback";

export interface ReleaseRollback {
  reason: RollbackReason;
  note?: string;
  mechanism?: RollbackMechanism;
  /** The commit on the default branch that undoes the release's merges —
   * pushed in every mode, so the next release cannot ship the bad change again. */
  revert_sha?: string;
  /** What was redeployed: the previous release's tag or the revert commit. */
  restored_ref?: string;
  run_url?: string;
  /** The earlier deployment the provider was told to serve, and the revert's
   * deployment promoted afterwards (provider_rollback only). */
  provider_deployment_id?: string;
  promoted_deployment_id?: string;
  /** What no mechanism can undo (migrations, flags, CDN) — from the tasks'
   * own rollback plans; the agent performs or reports each. */
  manual_steps?: string[];
  actor?: string;
  started_at: string;
  /** Stamped after every side effect the rollback completed. */
  progress_at?: string;
  detail?: string;
}

export type DeployWatchState = "pending" | "success" | "failure" | "no_signal" | "unknown";

/** One job inside the Actions run that carried the deploy. */
export interface DeployWatchJob {
  id: number;
  name: string;
  status: string;
  conclusion: string;
  url?: string;
}

/** One task-commit's deploy-watch answer, carried on a release's `deploy` field. */
export interface DeployWatchStatus {
  task_id: string;
  task_key?: string;
  repository_id: string;
  env: string;
  merge_commit_sha: string;
  state: DeployWatchState;
  signal: string;
  detail?: string;
  run_id?: number;
  run_url?: string;
  failed_job?: DeployWatchJob;
  contexts?: string[];
  health_url?: string;
  logs_url?: string;
  auto_rollback: boolean;
  health_window_until?: string;
  checked_at: string;
}

/** A batch release's build-and-publish command run on this machine (executor
 * `local`). */
export interface ReleaseLocalRun {
  argv: string[];
  log_path?: string;
  exit_code?: number;
  /** The last ~120 lines of the command's combined output. */
  tail?: string;
  started_at: string;
  finished_at?: string;
  error?: string;
}

/** One platform's store build of a batch release (executor `store`): the
 * deploy is done when the store's internal channel shows a build other than
 * the baseline it had before. */
export interface ReleaseStoreBuild {
  platform: string;
  engine?: string;
  baseline_build?: string;
  build?: string;
  error?: string;
}

/** One shipment of one component: the merge commits it carries, how it was
 * deployed, what production looked like afterwards and what was decided. */
export interface Release {
  id: string;
  repository_id: string;
  component_id?: string;
  version: string;
  mode: DeliveryMode;
  executor?: DeliveryExecutor;
  status: ReleaseStatus;
  /** The commit this release puts in production: the task's merge commit, or
   * the default branch head a batch was cut at. */
  commit_sha?: string;
  tag?: string;
  notes?: string;
  /** The delivery profile the release was opened under, frozen so a later
   * edit cannot change what an in-flight release is judged by. */
  profile: ComponentDelivery;
  deploy?: DeployWatchStatus;
  local_run?: ReleaseLocalRun;
  store_builds?: ReleaseStoreBuild[];
  checks: ReleaseChecks;
  /** The release engineer's (or a human's) closing note. */
  verdict?: string;
  rollback?: ReleaseRollback;
  /** Set with status `failed`. */
  failure_reason?: string;
  card_task_id?: string;
  tasks: ReleaseTaskRef[];
  created_at: string;
  updated_at: string;
  deploy_started_at?: string;
  deployed_at?: string;
  verify_until?: string;
  finished_at?: string;
  /** Set when a human cut this batch release. */
  cut_at?: string;
  /** A rollback the release engineer proposed with auto rollback off, waiting
   * on a person; null once approved, dismissed or moot. */
  rollback_proposal?: ReleaseRollbackProposal | null;
  /** Whether POST .../rollback would be accepted now, as the server decides it. */
  rollback_allowed?: boolean;
  /** Why not, when `rollback_allowed` is false ("" when it is allowed). */
  rollback_refusal?: string;
  /** A person dismissed the proposal; until another issue is put down to the
   * release, the release engineer cannot propose it again. */
  rollback_dismissal?: ReleaseRollbackDismissal | null;
  /** A cut the release engineer prepared for this draft because a person
   * asked for one; null once the release is cut or the proposal dismissed. */
  cut_proposal?: ReleaseCutProposal | null;
}

export interface ReleaseCutProposal {
  proposed_at: string;
  by: string;
  version: string;
  notes?: string;
}

export interface ReleaseRollbackDismissal {
  dismissed_at: string;
  /** The issue the dismissed proposal answered. */
  incident_id?: string | null;
}

/** domain.RollbackProposal: nothing ran; a person approves (rolls back) or
 * dismisses it. */
export interface ReleaseRollbackProposal {
  proposed_at: string;
  /** domain.ReleaseActor: "agent", "human" or "system". */
  by: string;
  reason: RollbackReason;
  /** The proposer's own words. */
  note?: string;
  /** The issue this release was attributed, when the proposal answers one. */
  incident_id?: string | null;
}

/** domain.RollbackRefusal*: why a rollback would be refused now; an unknown
 * one is shown as sent. */
export type RollbackRefusal =
  | "newer_shipped"
  | "newer_open"
  | "not_deployed"
  | "too_old"
  | "no_released"
  | "unresolved"
  | "wrong_status"
  | "not_configured";

export const ROLLBACK_REFUSALS: RollbackRefusal[] = [
  "newer_shipped",
  "newer_open",
  "not_deployed",
  "too_old",
  "no_released",
  "unresolved",
  "wrong_status",
  "not_configured",
];

/** GET .../cut-preview: what cutting a batch component's draft release right
 * now would produce, before a human commits to a version. */
export interface ReleaseCutPreview {
  suggested_version: string;
  previous_version?: string;
  /** The tag `suggested_version` would get, from the profile's tag pattern. */
  tag?: string;
  commit_sha: string;
  /** Generated release notes markdown. */
  notes: string;
  tasks: ReleaseTaskRef[];
}

export interface ReleaseCutRequest {
  version: string;
  notes: string;
}

/** What merging a task set in motion; carried on the merge result so the
 * release engineer knows its next step without another call. */
export interface ReleaseOpening {
  mode: DeliveryMode;
  release_id?: string;
  status?: ReleaseStatus;
  /** True when the merge was the whole release (mode none). */
  released?: boolean;
  /** True when the component's delivery profile has not been confirmed:
   * nothing deploys and the task waits in done. */
  unconfirmed?: boolean;
  next: string;
}

// ---------------------------------------------------------------------------
// Maps & review (Phase 3): the project architecture map and the all-projects
// workspace map. Mirrors server/internal/domain/project_map.go's JSON tags
// exactly. `GET /v1/projects/map` is registered before `/v1/projects/:id`.
// ---------------------------------------------------------------------------

/** The column a node sits in: callers on the left, what they call to the
 * right. "library" is shown only when the map's library toggle is on. */
export type MapTier = "client" | "service" | "library" | "data" | "external";

export type MapNodeKind = "component" | "resource";

/** A component or a resource on one project's architecture map. `foreign`
 * marks a component of another project, drawn only because one of this
 * project's edges reaches it. */
export interface MapNode {
  id: string;
  kind: MapNodeKind;
  tier: MapTier;
  label: string;
  role?: ComponentRole;
  resource_kind?: ResourceKind;
  vendor?: string;
  component_id?: string;
  resource_id?: string;
  repository_id?: string;
  repository_name?: string;
  path?: string;
  project_ids?: string[];
  foreign: boolean;
  stack_summary?: string;
  provider?: CloudProviderKind;
  health?: CloudResourceStatus;
  error_count_24h?: number;
  /** The other projects linking the same resource. */
  shared_with?: ProjectRef[];
}

export interface MapEdge {
  id: string;
  link_id: string;
  from: string;
  to: string;
  protocol: LinkProtocol;
  detail?: string;
  status: LinkStatus;
  source: LinkSource;
  env_vars?: string[];
  /** Set when the edge leaves the project the map is for. */
  cross_project: boolean;
}

/** GET /v1/projects/:projectId/map. */
export interface ProjectMap {
  project: ProjectRef;
  nodes: MapNode[];
  edges: MapEdge[];
}

export interface WorkspaceMapRepository {
  id: string;
  name: string;
  shape: RepoShape;
  components: ComponentSummary[];
}

export interface WorkspaceMapProject {
  id: string;
  name: string;
  type: ProjectType;
  repositories: WorkspaceMapRepository[];
}

/** Aggregates every link between two projects; independent projects simply
 * have none. */
export interface WorkspaceMapEdge {
  from_project_id: string;
  to_project_id: string;
  links: number;
  suggested: number;
  protocols: LinkProtocol[];
  examples: string[];
}

export interface WorkspaceSharedResource {
  resource: ResourceRefView;
  project_ids: string[];
}

export type IssueProvider = "github" | "jira";

/**
 * A GitHub or Jira issue before it is a task. `imported_task` is set when the
 * issue already became one, so the dialog offers that task instead of a second
 * import.
 */
export interface ExternalIssue {
  provider: IssueProvider;
  /** github: "owner/repo#12"; jira: "PROJ-12". */
  key: string;
  title: string;
  url: string;
  /** github: "open" | "closed"; jira: the status name, e.g. "To Do". */
  state: string;
  labels: string[];
  updated_at: string;
  imported_task: { id: string; key: string; repository_id: string } | null;
}

/** Ties one task to the issue it came from; an issue split into several tasks has one per task. */
export interface IssueLink {
  provider: IssueProvider;
  key: string;
  url: string;
  title: string;
  created_at: string;
  /** Set once TaskTrooper closed the issue or moved it to done. */
  closed_at: string | null;
}

/**
 * The product manager turning an imported issue into board tasks. "" when no
 * conversion was asked for; "needs_input" when it waits on an answer in its chat.
 */
export type IssueConversionStatus =
  | ""
  | "pending"
  | "converting"
  | "converted"
  | "needs_input"
  | "failed"
  | "skipped";

/** One per imported issue. */
export interface IssueImport {
  id: string;
  provider: IssueProvider;
  key: string;
  repository_id: string;
  url: string;
  title: string;
  /** The task opened straight from the issue; null once the conversion replaced it. */
  intake_task_id: string | null;
  conversion_status: IssueConversionStatus;
  /** The product manager's chat for this issue. */
  conversion_session_id: string | null;
  conversion_error?: string;
  closed_at: string | null;
}

/** GET/PUT /v1/settings/jira. Neither shape ever carries the token. */
export interface JiraStatus {
  connected: boolean;
  /** "" when not connected, else e.g. "https://acme.atlassian.net". */
  site_url: string;
  email: string;
  /** Only in the PUT answer. */
  display_name?: string;
}

export interface JiraProject {
  key: string;
  name: string;
}

/** GET/PUT /v1/settings/issue-sync. */
export interface IssueSyncSettings {
  /** Issues carrying this label are imported automatically. */
  label: string;
  github_auto_import: boolean;
  jira_auto_import: boolean;
  /** Comment on the issue and close it once its tasks are done. */
  write_back: boolean;
  /** Let the product manager turn each imported issue into board tasks. */
  convert_with_pm: boolean;
  jira_projects: { project_key: string; repository_id: string }[];
}

/** GET /v1/projects/map. */
export interface WorkspaceMap {
  projects: WorkspaceMapProject[];
  unassigned: WorkspaceMapRepository[];
  edges: WorkspaceMapEdge[];
  shared_resources: WorkspaceSharedResource[];
}

// ---------------------------------------------------------------------------
// Design systems: one base per project (scope "project") plus an optional
// layer per repository (scope "repository") that adds to or overrides it.
// Mirrors server/internal/domain/design_system.go and
// application/designsystem's views. Versions are proposed by a `design` task
// and approved by approving that task in analiz_review.
// ---------------------------------------------------------------------------

export type DesignSystemScope = "project" | "repository";

export type DesignSystemStatus = "in_review" | "approved" | "superseded";

/** A DTCG token tree: groups are objects; a token is an object with `$value` and an optional `$type`. */
export type DesignTokenTree = Record<string, unknown>;

export type DesignLintCode =
  | "unresolved_alias"
  | "invalid_color"
  | "contrast_below_aa"
  | "empty_group"
  | "missing_section";

export type DesignLintSeverity = "error" | "warning";

/** One problem in a version's tokens or DESIGN.md (domain.DesignLintFinding): codes and values, never prose. */
export interface DesignLintFinding {
  code: DesignLintCode;
  severity: DesignLintSeverity;
  /** Token path, e.g. "color.accent". */
  path?: string;
  /** The other half of a contrast pair, e.g. "color.on-accent". */
  related_path?: string;
  /** The offending value; for missing_section the section's name. */
  value?: string;
  /** Contrast ratio, e.g. 1.82 (AA needs 4.5). */
  ratio?: number;
}

/** One file a repository keeps its design system in, rendered from the effective version. */
export interface DesignSystemFile {
  path: string;
  content: string;
}

/** An approved design task the task derives from or is blocked by, with its documents. */
export interface TaskDesignReference {
  task_id: string;
  key: string;
  title: string;
  task_type: string;
  column: TaskColumn;
  repository_id: string;
  documents: TaskDocument[];
}

export interface TaskDesignSystemSummary {
  project_id?: string;
  project_name?: string;
  base_version?: number;
  layer_version?: number;
  ambiguous?: boolean;
}

/** GET /v1/repositories/:id/tasks/:taskId/design. */
export interface TaskDesign {
  references: TaskDesignReference[];
  design_system?: TaskDesignSystemSummary;
}

export interface DesignSystemVersion {
  id: string;
  scope: DesignSystemScope;
  project_id?: string;
  repository_id?: string;
  version: number;
  status: DesignSystemStatus;
  /** DESIGN.md markdown. */
  design_md: string;
  tokens: DesignTokenTree;
  /** Component inventory markdown. */
  inventory_md: string;
  /** Why a repository layer differs from the base. */
  rationale: string;
  source_task_id?: string;
  source_task_key?: string;
  /** The source task's repository, which addresses its analysis review page. */
  source_task_repository_id?: string;
  created_by: string;
  created_at: string;
  updated_at: string;
  approved_at?: string;
  /** Computed on read; absent when there is nothing to report. */
  lint?: DesignLintFinding[];
}

/** The design task a Design System tab opened (the latest one). */
export interface DesignTaskRef {
  id: string;
  repository_id: string;
  key: string;
  title: string;
  column: TaskColumn;
  open: boolean;
  /** Open with nobody holding it: no agent has the designer role yet. */
  waiting_for_designer?: boolean;
}

export interface DesignSystemRepositorySummary {
  id: string;
  name: string;
  kind: string;
  layer?: DesignSystemVersion;
  pending_layer: boolean;
  builds_on_this_project: boolean;
  ambiguous: boolean;
}

/** GET /v1/projects/:projectId/design-system. */
export interface ProjectDesignSystemView {
  project: InitiativeProject;
  /** The approved base. */
  current?: DesignSystemVersion;
  /** in_review proposals; approving their source design task approves them. */
  pending: DesignSystemVersion[];
  /** Every version, newest first. */
  versions: DesignSystemVersion[];
  repositories: DesignSystemRepositorySummary[];
  request?: DesignTaskRef;
}

export interface EffectiveDesignSystem {
  repository_id: string;
  project?: { id: string; name: string };
  base?: DesignSystemVersion;
  layer?: DesignSystemVersion;
  /** The base's tokens with the layer merged on top. */
  tokens: DesignTokenTree;
  /** The repository belongs to several projects with a base and none was chosen. */
  ambiguous?: boolean;
}

export interface DesignSystemProjectChoice {
  project: { id: string; name: string };
  base_version?: number;
}

/** GET /v1/repositories/:id/design-system. */
export interface RepositoryDesignSystemView {
  repository_id: string;
  repository_name: string;
  repository_kind: string;
  effective: EffectiveDesignSystem;
  /** The explicit choice; absent = automatic. */
  base_project_id?: string;
  project_choices: DesignSystemProjectChoice[];
  pending_layers: DesignSystemVersion[];
  layer_versions: DesignSystemVersion[];
  /** Token paths the layer overrides, e.g. "color.primary". */
  overrides: string[];
  /** Checks of the merged tokens: a layer can break a contrast pair the base had right. */
  lint: DesignLintFinding[];
  request?: DesignTaskRef;
}

/** 201 `created: true` for a new design task, 200 `created: false` with the one already open. */
export interface DesignSystemGenerateResult {
  task: BoardTask;
  created: boolean;
  /** No agent holds the designer role yet; the task waits unassigned and nobody else picks it up. */
  waiting_for_designer?: boolean;
}

export interface TelemetrySettings {
  base_url: string;
  configured: boolean;
}

export interface TelemetryConnectionTest {
  ok: boolean;
  error?: string;
}

export interface TelemetryStatus {
  configured: boolean;
  reachable: boolean;
}

/** The product's read API is reached only through the app server's proxy, so
 * the key never leaves it. `path` is the product's own, below /api/v1. */
export const TELEMETRY_NOT_CONFIGURED = "telemetry_not_configured";

export function telemetryProxyPath(path: string, query?: Record<string, string | number | boolean | undefined>): string {
  const params = new URLSearchParams();
  for (const [k, v] of Object.entries(query ?? {})) {
    if (v !== undefined && v !== "") params.set(k, String(v));
  }
  const qs = params.toString();
  const clean = path.replace(/^\/+/, "");
  return `/v1/telemetry/proxy/${clean}${qs ? `?${qs}` : ""}`;
}


// ---- Audience research: synthetic personas, studies and reports ----

export type AudienceStatus = "draft" | "building" | "ready" | "failed";

export interface AudienceSegment {
  name: string;
  description?: string;
  count?: number;
}

export interface AudienceBrief {
  product: string;
  segments?: AudienceSegment[];
  locations?: string;
  current_solutions?: string;
  pricing?: string;
  topic?: string;
  language?: string;
}

export interface Audience {
  id: string;
  name: string;
  repository_id?: string;
  status: AudienceStatus;
  brief: AudienceBrief;
  persona_target: number;
  generation: number;
  error?: string;
  created_at: string;
  updated_at: string;
  built_at?: string;
  persona_count: number;
  study_count: number;
}

export interface PersonaProfile {
  age?: number;
  role?: string;
  location?: string;
  bio?: string;
  goals?: string[];
  pains?: string[];
  current_solution?: string;
  budget?: string;
  tech_savviness?: string;
  personality?: string;
  quote?: string;
}

export interface AudiencePersona extends PersonaProfile {
  id: string;
  audience_id: string;
  ordinal: number;
  generation: number;
  name: string;
  segment?: string;
}

export type AudienceStudyStatus = "draft" | "running" | "interviewed" | "synthesizing" | "done" | "failed" | "cancelled";

export type StudyKind = "user_interviews" | "landing_page_test" | "message_testing" | "ab_test";

export const STUDY_KINDS: readonly StudyKind[] = ["user_interviews", "landing_page_test", "message_testing", "ab_test"];

export interface StudyPageInput {
  url?: string;
  copy?: string;
}

export interface StudyInputs {
  intent?: string;
  pages?: StudyPageInput[];
  variants?: string[];
}

export type ScriptState = "none" | "generating" | "awaiting_approval" | "approved" | "failed";

export interface ScriptSection {
  title: string;
  questions: string[];
}

export interface StudyScript {
  sections: ScriptSection[];
}

export interface NamedScore {
  name: string;
  value: number;
}

export interface LandingReport {
  intent?: string;
  source?: string;
  clarity_mean: number;
  clarity_by_segment?: NamedScore[];
}

export interface VariantReport {
  variant: number;
  text: string;
  rank: number;
  clarity: number;
  relevance: number;
  credibility: number;
  appeal: number;
  overall: number;
  best_pct: number;
  by_segment?: NamedScore[];
}

export interface MessageReport {
  variants: VariantReport[];
  winner: number;
  rewrites?: { persona: string; segment?: string; role?: string; text: string }[];
}

export interface ArmMetric {
  mean: number;
  median: number;
}

/** One scorecard question across the two versions: every person scored both. diff is B's mean minus A's. */
export interface ABMetric {
  a: ArmMetric;
  b: ArmMetric;
  diff: number;
  a_higher: number;
  b_higher: number;
  same: number;
  effect_size: number;
  effect_label: "negligible" | "small" | "medium" | "large";
}

export interface ABSide {
  label: "A" | "B";
  source?: string;
  /** People who preferred this version. */
  wins: number;
  win_pct: number;
  /** Mean act-now score of this version over everyone. */
  mean_score: number;
  act_pct: number;
  win_pct_by_segment?: NamedScore[];
  issues?: ReportTheme[];
  reasons?: ReportTheme[];
  quotes?: { persona: string; segment?: string; role?: string; text: string; version?: "A" | "B" }[];
}

export interface ABReport {
  sides: [ABSide, ABSide];
  act: ABMetric;
  clarity: ABMetric;
  winner: "A" | "B" | "tie";
  confidence: "clear" | "lean" | "toss-up";
  first_shown_win_pct: number;
}

export interface PriceTest {
  price: number;
  buy_pct: number;
  asked: number;
}

export interface ReportBucket {
  from: number;
  to: number;
  count: number;
}

export interface ReportMetrics {
  respondents: number;
  failed: number;
  intent_distribution: number[];
  intent_mean: number;
  yes: number;
  maybe: number;
  no: number;
  would_pay_now_pct: number;
  price: {
    currency: string;
    answered: number;
    not_willing: number;
    min: number;
    p25: number;
    median: number;
    mean: number;
    p75: number;
    max: number;
    histogram: ReportBucket[];
    tests?: PriceTest[];
  };
}

export interface ReportTheme {
  label: string;
  count: number;
  pct: number;
  personas?: string[];
}

export interface AudienceReport {
  kind?: StudyKind;
  generated_at: string;
  summary: string;
  verdict: { label: "strong" | "promising" | "weak" | "poor"; score: number; rationale?: string };
  metrics: ReportMetrics;
  segments: { name: string; respondents: number; intent_mean: number; yes_pct: number; median_price: number; insight?: string }[];
  objections: ReportTheme[];
  needs: ReportTheme[];
  alternatives: ReportTheme[];
  quotes: { persona: string; segment?: string; role?: string; text: string; topic?: string; sentiment?: "positive" | "negative" | "neutral"; version?: "A" | "B" }[];
  recommendations: { title: string; detail?: string; priority?: "high" | "medium" | "low" }[];
  open_questions?: { question: string; digest: string }[];
  strengths?: ReportTheme[];
  landing?: LandingReport;
  messages?: MessageReport;
  ab?: ABReport;
  methodology: string;
  disclaimer: string;
  synthesis_failed?: boolean;
}

export interface AudienceStudy {
  id: string;
  audience_id: string;
  audience_name?: string;
  title: string;
  goal?: string;
  kind: StudyKind;
  inputs: StudyInputs;
  script?: StudyScript;
  script_state: ScriptState;
  script_calls: number;
  script_version: number;
  script_approved_version: number;
  script_approved_at?: string;
  script_approved_by?: string;
  questions: string[];
  price_points: number[];
  currency: string;
  status: AudienceStudyStatus;
  persona_total: number;
  persona_done: number;
  persona_failed: number;
  calls_estimate: number;
  error?: string;
  report?: AudienceReport;
  created_at: string;
  started_at?: string;
  /** The study this one re-ran after the product changed, and the note of what changed. */
  parent_study_id?: string;
  changes?: string;
  finished_at?: string;
}

export interface StudyMetricChange {
  key: string;
  before: number;
  after: number;
  delta: number;
}

export interface StudySegmentChange {
  name: string;
  before_intent: number;
  after_intent: number;
  before_yes_pct: number;
  after_yes_pct: number;
}

export type ThemeChangeStatus = "resolved" | "new" | "up" | "down" | "same";

export interface StudyThemeChange {
  label: string;
  before_count: number;
  after_count: number;
  before_pct: number;
  after_pct: number;
  status: ThemeChangeStatus;
}

export interface StudyPersonChange {
  persona_id: string;
  name: string;
  segment?: string;
  before_intent: number;
  after_intent: number;
  before_verdict: string;
  after_verdict: string;
  before_quote?: string;
  after_quote?: string;
}

export interface StudyRef {
  id: string;
  title: string;
  finished_at?: string;
  respondents: number;
}

/** What changed between two finished studies of one audience; computed, no model asked. */
export interface StudyComparison {
  before: StudyRef;
  after: StudyRef;
  kind: StudyKind;
  changes?: string;
  paired: number;
  improved: number;
  worse: number;
  same: number;
  verdict: StudyMetricChange;
  verdict_labels: [string, string];
  metrics: StudyMetricChange[];
  segments: StudySegmentChange[];
  objections: StudyThemeChange[];
  needs: StudyThemeChange[];
  alternatives: StudyThemeChange[];
  strengths: StudyThemeChange[];
  people: StudyPersonChange[];
}

export interface AudienceDetail extends Audience {
  personas: AudiencePersona[];
  studies: AudienceStudy[];
  build_calls: number;
}

export interface StudyAnswer {
  id: string;
  persona_id?: string;
  persona: PersonaProfile & { name: string; segment?: string; ordinal?: number };
  status: "ok" | "failed";
  answers: {
    intent_score: number;
    verdict: "yes" | "maybe" | "no";
    would_pay_now: boolean;
    reasoning?: string;
    max_price?: number;
    price_reactions?: { price: number; would_buy: boolean; comment?: string }[];
    missing?: string[];
    objections?: string[];
    alternatives?: string[];
    quote?: string;
    answers?: { question: string; answer: string }[];
    landing?: { first_impression?: string; clarity_score: number; trust_signals?: string[]; change?: string };
    ratings?: { variant: number; clarity: number; relevance: number; credibility: number; appeal: number; comment?: string }[];
    best_variant?: number;
    stronger?: string;
    page_a?: PageAssessment;
    page_b?: PageAssessment;
    preferred?: "a" | "b";
    shown_first?: "a" | "b";
  };
  error?: string;
}

export interface PendingPerson extends PersonaProfile {
  persona_id: string;
  ordinal: number;
  name: string;
  segment?: string;
}

export interface PageAssessment {
  first_impression?: string;
  clarity_score: number;
  act_score: number;
  verdict: "yes" | "maybe" | "no";
  objections?: string[];
  missing?: string[];
  trust_signals?: string[];
  change?: string;
}

export interface StudyFollowUp {
  group_id: string;
  question: string;
  asked_at: string;
  asked: number;
  replies: { persona_id?: string; persona: string; text: string }[];
}

export interface AudienceStudyDetail extends AudienceStudy {
  answers: StudyAnswer[];
  pending: PendingPerson[];
  follow_ups: StudyFollowUp[];
  running: boolean;
}

export interface AudienceChatMessage {
  id: string;
  persona_id: string;
  study_id?: string;
  role: "user" | "persona";
  content: string;
  created_at: string;
}

export interface AudienceRuntime {
  ready: boolean;
  agent?: string;
  provider?: string;
  model?: string;
  /** The person picked the provider and model themselves. */
  chosen?: boolean;
}

export interface AudienceInput {
  name?: string;
  repository?: string;
  brief?: AudienceBrief;
  persona_target?: number;
}

export interface StudyPlanInput {
  title?: string;
  goal?: string;
  kind?: StudyKind;
  inputs?: StudyInputs;
  questions?: string[];
  script?: StudyScript;
  price_points?: number[];
  currency?: string;
}

export const AUDIENCE_NO_RUNTIME = "audience_no_runtime";


// --- remote access (the phone app), contract section 9 ---

export type RemoteDeviceRole = "operator" | "viewer";

export interface RemoteAccessStatus {
  enabled: boolean;
  /** The loopback port of the remote listener; 0 when it is off. */
  port: number;
  server_name: string;
  device_count: number;
  pending_pairings: number;
}

export interface RemotePairing {
  id: string;
  /** The 12-character code without separators. */
  code: string;
  /** The same code grouped for a person, `K7QD-2M9W-XH4T`. */
  code_display: string;
  /** `tasktrooper://pair?...`: what the QR code carries. */
  uri: string;
  expires_at: string;
}

export interface RemotePairingRequest {
  role: RemoteDeviceRole;
  /** 0 = never expires. */
  expires_in_days: number;
  public_url: string;
  device_label?: string;
}

export interface RemoteDevice {
  id: string;
  name: string;
  platform?: string;
  role: RemoteDeviceRole;
  created_at: string;
  last_seen_at?: string | null;
  expires_at?: string | null;
  revoked_at?: string | null;
}

export type RemoteAuditKind = "request" | "auth_failed" | "pair" | "pair_failed" | "revoke" | "rate_limited";

export interface RemoteAuditEntry {
  id: string | number;
  at: string;
  device_id?: string | null;
  device_name?: string | null;
  method?: string;
  route?: string;
  status?: number;
  kind: RemoteAuditKind;
}


export const api = {
  health: () => request<HealthResponse>("/health"),

  searchIssues: (params: { provider: IssueProvider; repositoryId?: string; project?: string; q?: string }) => {
    const query = new URLSearchParams({ provider: params.provider });
    if (params.repositoryId) query.set("repository_id", params.repositoryId);
    if (params.project) query.set("project", params.project);
    if (params.q) query.set("q", params.q);
    return request<{ issues: ExternalIssue[] }>(`/v1/issues/search?${query.toString()}`);
  },
  importIssue: (provider: IssueProvider, key: string, repositoryId: string) =>
    request<{ task: BoardTask; link: IssueLink; import: IssueImport }>("/v1/issues/import", {
      method: "POST",
      body: JSON.stringify({ provider, key, repository_id: repositoryId }),
    }),
  convertIssueImport: (importId: string) =>
    request<{ import: IssueImport }>(`/v1/issues/imports/${encodeURIComponent(importId)}/convert`, {
      method: "POST",
    }),
  getTaskIssueLink: (repositoryId: string, taskId: string) =>
    request<{ link: IssueLink | null; import: IssueImport | null }>(
      `/v1/repositories/${encodeURIComponent(repositoryId)}/tasks/${encodeURIComponent(taskId)}/issue-link`,
    ),
  getJiraStatus: () => request<JiraStatus>("/v1/settings/jira"),
  setJira: (input: { site_url: string; email: string; api_token: string }) =>
    request<JiraStatus>("/v1/settings/jira", { method: "PUT", body: JSON.stringify(input) }),
  disconnectJira: () => request<void>("/v1/settings/jira", { method: "DELETE" }),
  listJiraProjects: () => request<{ projects: JiraProject[] }>("/v1/settings/jira/projects"),
  getIssueSyncSettings: () => request<IssueSyncSettings>("/v1/settings/issue-sync"),
  updateIssueSyncSettings: (settings: IssueSyncSettings) =>
    request<IssueSyncSettings>("/v1/settings/issue-sync", {
      method: "PUT",
      body: JSON.stringify(settings),
    }),
  telemetrySettings: () => request<TelemetrySettings>("/v1/telemetry/settings"),
  saveTelemetrySettings: (data: { base_url: string; api_key?: string }) =>
    request<TelemetrySettings>("/v1/telemetry/settings", { method: "PUT", body: JSON.stringify(data) }),
  testTelemetry: (data?: { base_url?: string; api_key?: string }) =>
    request<TelemetryConnectionTest>("/v1/telemetry/settings/test", { method: "POST", ...(data ? { body: JSON.stringify(data) } : {}) }),
  audienceRuntime: () => request<AudienceRuntime>("/v1/audience-research/status"),
  setAudienceRuntime: (provider: string, model: string) =>
    request<AudienceRuntime>("/v1/audience-research/runtime", {
      method: "PUT",
      body: JSON.stringify({ provider, model }),
    }),
  audiences: () => request<{ audiences: Audience[] }>("/v1/audiences"),
  createAudience: (data: AudienceInput) => request<Audience>("/v1/audiences", { method: "POST", body: JSON.stringify(data) }),
  audience: (id: string) => request<AudienceDetail>(`/v1/audiences/${id}`),
  updateAudience: (id: string, data: AudienceInput) =>
    request<Audience>(`/v1/audiences/${id}`, { method: "PATCH", body: JSON.stringify(data) }),
  deleteAudience: (id: string) => request<void>(`/v1/audiences/${id}`, { method: "DELETE" }),
  buildAudience: (id: string) => request<Audience>(`/v1/audiences/${id}/build`, { method: "POST" }),
  cancelAudienceBuild: (id: string) => request<void>(`/v1/audiences/${id}/build/cancel`, { method: "POST" }),
  planAudienceStudy: (audienceId: string, data: StudyPlanInput) =>
    request<AudienceStudy>(`/v1/audiences/${audienceId}/studies`, { method: "POST", body: JSON.stringify(data) }),
  audienceStudies: (audienceId?: string) =>
    request<{ studies: AudienceStudy[] }>(`/v1/audience-studies${audienceId ? `?audience_id=${encodeURIComponent(audienceId)}` : ""}`),
  audienceStudy: (id: string) => request<AudienceStudyDetail>(`/v1/audience-studies/${id}`),
  rerunAudienceStudy: (id: string, changes: string) =>
    request<AudienceStudy>(`/v1/audience-studies/${id}/rerun`, { method: "POST", body: JSON.stringify({ changes }) }),
  compareAudienceStudy: (id: string, withId?: string) =>
    request<StudyComparison>(`/v1/audience-studies/${id}/compare${withId ? `?with=${encodeURIComponent(withId)}` : ""}`),
  updateAudienceStudy: (id: string, data: StudyPlanInput) =>
    request<AudienceStudy>(`/v1/audience-studies/${id}`, { method: "PATCH", body: JSON.stringify(data) }),
  deleteAudienceStudy: (id: string) => request<void>(`/v1/audience-studies/${id}`, { method: "DELETE" }),
  startAudienceStudy: (id: string, opts: { manualReport?: boolean } = {}) =>
    request<AudienceStudy>(`/v1/audience-studies/${id}/start`, {
      method: "POST",
      body: JSON.stringify({ user_approved: true, manual_report: opts.manualReport ?? false }),
    }),
  approveAudienceStudyScript: (id: string, version: number) =>
    request<AudienceStudy>(`/v1/audience-studies/${id}/script/approve`, { method: "POST", body: JSON.stringify({ version }) }),
  generateAudienceStudyScript: (id: string) =>
    request<AudienceStudy>(`/v1/audience-studies/${id}/script`, { method: "POST" }),
  generateAudienceStudyReport: (id: string) =>
    request<AudienceStudy>(`/v1/audience-studies/${id}/report`, { method: "POST", body: JSON.stringify({ user_approved: true }) }),
  retryAudienceStudy: (id: string) =>
    request<AudienceStudy>(`/v1/audience-studies/${id}/retry`, { method: "POST", body: JSON.stringify({ user_approved: true }) }),
  cancelAudienceStudy: (id: string) => request<void>(`/v1/audience-studies/${id}/cancel`, { method: "POST" }),
  askAudienceResearch: (id: string, question: string) =>
    request<{ answer: string }>(`/v1/audience-studies/${id}/ask`, { method: "POST", body: JSON.stringify({ question }) }),
  askAudienceEveryone: (id: string, question: string) =>
    request<{ group_id: string; calls: number }>(`/v1/audience-studies/${id}/ask-everyone`, {
      method: "POST",
      body: JSON.stringify({ question }),
    }),
  followUpAudiencePersona: (studyId: string, personaId: string, question: string) =>
    request<AudienceChatMessage>(`/v1/audience-studies/${studyId}/personas/${personaId}/follow-up`, {
      method: "POST",
      body: JSON.stringify({ question }),
    }),
  audienceThread: (personaId: string) =>
    request<{ messages: AudienceChatMessage[] }>(`/v1/audience-personas/${personaId}/messages`),
  sendAudienceMessage: (personaId: string, message: string) =>
    request<AudienceChatMessage>(`/v1/audience-personas/${personaId}/messages`, { method: "POST", body: JSON.stringify({ message }) }),
  clearAudienceThread: (personaId: string) => request<void>(`/v1/audience-personas/${personaId}/messages`, { method: "DELETE" }),
  telemetryStatus: () => request<TelemetryStatus>("/v1/telemetry/status"),
  telemetryGet: <T>(path: string, query?: Record<string, string | number | boolean | undefined>) =>
    request<T>(telemetryProxyPath(path, query)),
  usageSummary: (days = 30, tz = "") =>
    request<UsageSummary>(`/v1/usage?days=${days}&tz=${encodeURIComponent(tz)}`),
  billingStatus: () => request<BillingStatus>("/v1/billing"),
  getBillingPlan: () => request<BillingPlan>("/admin/billing/plan"),
  updateBillingPlan: (data: Partial<Omit<BillingPlan, "period_start" | "updated_at">>) =>
    request<BillingPlan>("/admin/billing/plan", { method: "PUT", body: JSON.stringify(data) }),
  listModelPrices: () => request<{ prices: ModelPrice[] }>("/admin/billing/model-prices"),
  upsertModelPrice: (data: ModelPrice) =>
    request<ModelPrice>("/admin/billing/model-prices", { method: "PUT", body: JSON.stringify(data) }),
  deleteModelPrice: (model: string) =>
    request<void>(`/admin/billing/model-prices/${encodeURIComponent(model)}`, { method: "DELETE" }),

  setAgentCliDefaultModel: (flavor: AgentCLIFlavor, model: string) =>
    request<AgentCLIState>(`/v1/agent-cli/${flavor}/default-model`, {
      method: "PUT",
      body: JSON.stringify({ model }),
    }),

  listModels: (provider?: LLMProviderType) =>
    request<{ object: string; data: LLMModel[] }>(
      provider ? `/v1/models?provider=${encodeURIComponent(provider)}` : "/v1/models",
    ),

  getSettings: () => request<AppSettings>("/v1/settings"),
  mobileDevices: () => request<MobileDeviceListResponse>("/v1/settings/mobile-devices"),
  createMobileDevice: (body: CreateMobileDeviceRequest) =>
    request<MobileDeviceListResponse>("/v1/settings/mobile-devices", {
      method: "POST",
      body: JSON.stringify(body),
    }),
  // The id is path-encoded on every per-device call: it is server-minted, but
  // the env-configured device carries "" and must never silently address the
  // collection route instead — callers filter it out before getting here.
  updateMobileDevice: (id: string, body: UpdateMobileDeviceRequest) =>
    request<MobileDeviceListResponse>(`/v1/settings/mobile-devices/${encodeURIComponent(id)}`, {
      method: "PUT",
      body: JSON.stringify(body),
    }),
  deleteMobileDevice: (id: string) =>
    request<MobileDeviceListResponse>(`/v1/settings/mobile-devices/${encodeURIComponent(id)}`, {
      method: "DELETE",
    }),
  pairMobileDevice: (id: string, body: { pair_addr: string; code: string }) =>
    request<MobileDeviceListResponse>(`/v1/settings/mobile-devices/${encodeURIComponent(id)}/pair`, {
      method: "POST",
      body: JSON.stringify(body),
    }),
  connectMobileDevice: (id: string) =>
    request<MobileDeviceListResponse>(`/v1/settings/mobile-devices/${encodeURIComponent(id)}/connect`, {
      method: "POST",
    }),

  githubStatus: () =>
    request<GitHubConnectionStatus>("/v1/settings/github"),

  /** Verifies the token against GitHub before storing it; a bad one is a 400. */
  setGitHubToken: (token: string) =>
    request<GitHubConnectionStatus>("/v1/settings/github", {
      method: "PUT",
      body: JSON.stringify({ token }),
    }),

  disconnectGitHub: () =>
    request<GitHubConnectionStatus>("/v1/settings/github", { method: "DELETE" }),

  startGitHubDeviceFlow: () =>
    request<GitHubDeviceFlow>("/v1/settings/github/device", { method: "POST" }),

  /** Safe to call often: the server asks GitHub no faster than GitHub allows. */
  pollGitHubDeviceFlow: (id: string) => request<GitHubDeviceFlow>(`/v1/settings/github/device/${id}`),

  githubRunnerStatus: () => request<GitHubRunnerStatus>("/v1/settings/github/runner"),

  /** A repository not already on the list must be private and administered by this connection; a refusal is a 400 typed "github_runner_<code>". */
  setGitHubRunner: (data: { enabled: boolean; repos: string[] }) =>
    request<GitHubRunnerStatus>("/v1/settings/github/runner", {
      method: "PUT",
      body: JSON.stringify(data),
    }),

  githubOwners: () => request<{ owners: GitHubOwner[] }>("/v1/settings/github/owners"),

  githubOwnerRepos: (owner: string) =>
    request<{ repos: GitHubRepoInfo[] }>(
      `/v1/settings/github/repos?owner=${encodeURIComponent(owner)}`,
    ),

  importGitHubRepository: (data: {
    owner: string;
    name: string;
    clone_url?: string;
    description?: string;
    project_ids?: string[];
  }) =>
    request<Repository>("/v1/repositories/import", {
      method: "POST",
      body: JSON.stringify(data),
    }),

  updateSettings: (settings: Partial<AppSettings>) =>
    request<AppSettings>("/v1/settings", {
      method: "PUT",
      body: JSON.stringify(settings),
    }),

  listLLMProviders: () => request<LLMProvidersResponse>("/v1/llm/providers"),

  connectLLMProvider: (type: LLMProviderType, body: ConnectLLMProviderRequest) =>
    request<LLMProvidersResponse>(`/v1/llm/providers/${type}/connect`, {
      method: "POST",
      body: JSON.stringify(body),
    }),

  activateLLMProvider: (type: LLMProviderType) =>
    request<LLMProvidersResponse>(`/v1/llm/providers/${type}/activate`, {
      method: "POST",
    }),

  testLLMProvider: (type: LLMProviderType, body: ConnectLLMProviderRequest) =>
    request<{ ok: boolean }>(`/v1/llm/providers/${type}/test`, {
      method: "POST",
      body: JSON.stringify(body),
    }),

  disconnectLLMProvider: (type: LLMProviderType) =>
    request<LLMProvidersResponse>(`/v1/llm/providers/${type}`, {
      method: "DELETE",
    }),

  // Local agent CLIs. A separate surface from /v1/llm/providers on purpose:
  // those routes all mean "dial this base URL with this key" and the server
  // refuses host-executed providers on every one of them.
  getAgentCLIState: () => request<AgentCLIState>("/v1/agent-cli"),

  connectAgentCLI: (flavor: AgentCLIFlavor) =>
    request<AgentCLIState>(`/v1/agent-cli/${flavor}/connect`, { method: "POST" }),

  disconnectAgentCLI: (flavor: AgentCLIFlavor) =>
    request<AgentCLIState>(`/v1/agent-cli/${flavor}`, { method: "DELETE" }),

  createLLMEndpoint: (body: SaveLLMEndpointRequest) =>
    request<LLMProvidersResponse>("/v1/llm/endpoints", {
      method: "POST",
      body: JSON.stringify(body),
    }),

  updateLLMEndpoint: (id: string, body: SaveLLMEndpointRequest) =>
    request<LLMProvidersResponse>(`/v1/llm/endpoints/${id}`, {
      method: "PUT",
      body: JSON.stringify(body),
    }),

  deleteLLMEndpoint: (id: string) =>
    request<LLMProvidersResponse>(`/v1/llm/endpoints/${id}`, {
      method: "DELETE",
    }),

  testLLMEndpoint: (id: string, body: SaveLLMEndpointRequest) =>
    request<{ ok: boolean }>(`/v1/llm/endpoints/${id || "new"}/test`, {
      method: "POST",
      body: JSON.stringify(body),
    }),

  activateLLMEndpoint: (id: string) =>
    request<LLMProvidersResponse>(`/v1/llm/endpoints/${id}/activate`, {
      method: "POST",
    }),

  listSessions: (projectId?: string) =>
    request<{ sessions: Session[] }>(
      projectId ? `/v1/sessions?project_id=${encodeURIComponent(projectId)}` : "/v1/sessions",
    ),

  listAgentSessions: (agentId: string) =>
    request<{ sessions: Session[] }>(
      `/v1/sessions?agent_id=${encodeURIComponent(agentId)}`,
    ),

  createSession: (data: {
    title: string;
    model?: string;
    project_id?: string;
    agent_id?: string;
  }) =>
    request<Session>("/v1/sessions", {
      method: "POST",
      body: JSON.stringify(data),
    }),

  getSession: (id: string) =>
    request<{ session: Session; messages: SessionMessage[]; actions?: SessionAction[] }>(
      `/v1/sessions/${id}`,
    ),

  deleteSession: (id: string) =>
    request<void>(`/v1/sessions/${id}`, { method: "DELETE" }),

  /**
   * Stops the agent turn this session has in flight. `cancelled: false` means
   * there was nothing left to stop — the answer landed a moment before the
   * button was pressed — which is an ordinary outcome, not an error.
   *
   * Aborting the SSE request alone is not enough: that only closes the reader,
   * and the run keeps its row and finishes on the server. This is the half that
   * ends the run and writes the cancelled status.
   */
  cancelSessionRun: (sessionId: string, reason?: string) =>
    request<{ cancelled: boolean }>(`/v1/sessions/${sessionId}/cancel`, {
      method: "POST",
      body: JSON.stringify(reason ? { reason } : {}),
    }),

  sendMessage: (
    sessionId: string,
    content: string,
    fileIds?: string[],
    orchestrate?: boolean,
    mentions?: MessageMention[],
    attachmentIds?: string[],
  ) =>
    request<AgentResponse>(`/v1/sessions/${sessionId}/messages`, {
      method: "POST",
      body: JSON.stringify({
        content,
        role: "user",
        file_ids: fileIds ?? [],
        ...(orchestrate ? { orchestrate: true } : {}),
        ...(mentions && mentions.length > 0 ? { mentions } : {}),
        ...(attachmentIds && attachmentIds.length > 0 ? { attachment_ids: attachmentIds } : {}),
      }),
    }),

  /**
   * Same endpoint as sendMessage with `"stream": true`: a text/event-stream body
   * instead of one JSON reply, so a long agent turn shows its answer as it is
   * written instead of sitting frozen. EventSource cannot serve this — it only
   * does GET and cannot carry the Authorization header — so it is fetch plus a
   * ReadableStream reader.
   *
   * Aborting `options.signal` (or breaking out of the for-await) cancels the
   * body. That is deliberate and must stay: the closed connection is what tells
   * the backend nobody is reading, and it cancels the agent loop there rather
   * than keep spending the user's budget on a reply nobody will see.
   */
  sendMessageStream: async function* (
    sessionId: string,
    content: string,
    options: {
      fileIds?: string[];
      orchestrate?: boolean;
      mentions?: MessageMention[];
      attachmentIds?: string[];
      /** The user spoke this and hears the reply, in this language. */
      voice?: "tr" | "en";
      signal?: AbortSignal;
      /** Called for every chunk received, the server's keepalive comments included. */
      onAlive?: () => void;
    } = {},
  ): AsyncGenerator<ChatStreamEvent> {
    const { fileIds, orchestrate, mentions, attachmentIds, voice, signal, onAlive } = options;
    const res = await fetchWithTimeout(apiUrl(`/v1/sessions/${sessionId}/messages`), {
      method: "POST",
      headers: authHeaders({
        "Content-Type": "application/json",
        Accept: "text/event-stream",
      }),
      body: JSON.stringify({
        content,
        role: "user",
        stream: true,
        file_ids: fileIds ?? [],
        ...(orchestrate ? { orchestrate: true } : {}),
        ...(mentions && mentions.length > 0 ? { mentions } : {}),
        ...(attachmentIds && attachmentIds.length > 0 ? { attachment_ids: attachmentIds } : {}),
        ...(voice ? { voice } : {}),
      }),
      signal,
    });
    if (!res.ok) {
      throw await apiErrorFrom(res);
    }
    if (!res.body) {
      throw new ApiError("streaming response has no body", res.status);
    }

    const reader = res.body.getReader();
    const bytes = new TextDecoder();
    const frames = createChatStreamDecoder();
    try {
      for (;;) {
        const { done, value } = await reader.read();
        if (done) {
          // A body that ended without its terminator may still hold a whole
          // trailing frame.
          yield* frames.flush();
          return;
        }
        onAlive?.();
        // `stream: true` keeps a multi-byte character that straddles two network
        // chunks intact; without it every such character decodes as U+FFFD.
        for (const event of frames.push(bytes.decode(value, { stream: true }))) {
          yield event;
          if (event.kind === "done") return;
        }
      }
    } finally {
      // Also runs when the consumer breaks out of the loop or the signal fires:
      // release the body so the connection really closes.
      await reader.cancel().catch(() => {
        /* already closed */
      });
    }
  },

  sessionActivity: (sessionId: string) =>
    request<{ runs: SessionRun[] }>(`/v1/sessions/${sessionId}/activity`),

  sessionWakes: (sessionId: string) =>
    request<{ wakes: SessionWake[] }>(`/v1/sessions/${sessionId}/wakes`),

  stopSessionWakes: (sessionId: string, wakeId?: string) =>
    request<{ stopped: number }>(`/v1/sessions/${sessionId}/wakes${wakeId ? `/${wakeId}` : ""}`, {
      method: "DELETE",
    }),

  runSteps: (runId: string, since?: string) =>
    request<{ steps: SessionStep[] }>(
      `/v1/runs/${runId}/steps${since ? `?since=${encodeURIComponent(since)}` : ""}`,
    ),

  getRunPlan: (runId: string) => request<OrchestrationPlan>(`/v1/runs/${runId}/plan`),

  activeRuns: () => request<{ runs: SessionRun[] }>("/v1/activity/active"),

  listFiles: () => request<{ files: FileRecord[] }>("/v1/files"),

  uploadFile: async (file: File) => {
    const form = new FormData();
    form.append("file", file);
    // Goes through fetchWithTimeout like every other call: raw fetch
    // here meant an upload onto a sleeping workspace failed outright instead of
    // raising the waking overlay and retrying. Content-Type stays unset so the
    // browser writes the multipart boundary itself.
    const res = await fetchWithTimeout(apiUrl("/v1/files"), {
      method: "POST",
      headers: authHeaders(),
      body: form,
    });
    if (!res.ok) {
      throw new Error(await res.text());
    }
    return res.json() as Promise<FileRecord>;
  },

  deleteFile: (id: string) =>
    request<void>(`/v1/files/${id}`, { method: "DELETE" }),

  /**
   * Binary attachment upload (images/documents, stored in Postgres) — a
   * parallel concept to uploadFile above, which feeds the RAG text pipeline.
   * Mirrors uploadFile's raw fetch: FormData sets its own multipart boundary,
   * so no manual Content-Type.
   */
  uploadAttachment: async (file: File, repositoryId?: string) => {
    const form = new FormData();
    form.append("file", file);
    if (repositoryId) {
      form.append("repository_id", repositoryId);
    }
    const res = await fetchWithTimeout(apiUrl("/v1/attachments"), {
      method: "POST",
      headers: authHeaders(),
      body: form,
    });
    if (!res.ok) {
      throw await apiErrorFrom(res);
    }
    return res.json() as Promise<AttachmentMeta>;
  },

  deleteAttachment: (id: string) =>
    request<void>(`/v1/attachments/${id}`, { method: "DELETE" }),

  /**
   * Fetches an attachment's bytes with the Authorization header and returns a
   * Blob. <img>/<a> tags cannot carry the header, so rendering always goes
   * through this (see useAttachmentBlob) instead of attachmentUrl directly.
   */
  fetchAttachmentBlob: async (id: string) => {
    const res = await fetchWithTimeout(attachmentUrl(id), {
      method: "GET",
      headers: authHeaders(),
    });
    if (!res.ok) {
      throw await apiErrorFrom(res);
    }
    return res.blob();
  },

  listTaskAttachments: (repositoryId: string, taskId: string) =>
    request<{ attachments: AttachmentMeta[] }>(
      `/v1/repositories/${repositoryId}/tasks/${taskId}/attachments`,
    ),

  linkTaskAttachment: (repositoryId: string, taskId: string, attachmentId: string) =>
    request<AttachmentMeta>(`/v1/repositories/${repositoryId}/tasks/${taskId}/attachments`, {
      method: "POST",
      body: JSON.stringify({ attachment_id: attachmentId }),
    }),

  unlinkTaskAttachment: (repositoryId: string, taskId: string, attachmentId: string) =>
    request<void>(`/v1/repositories/${repositoryId}/tasks/${taskId}/attachments/${attachmentId}`, {
      method: "DELETE",
    }),

  listTools: (all?: boolean) =>
    request<{ tools: { function: { name: string; description: string } }[] }>(
      all ? "/v1/tools?all=true" : "/v1/tools",
    ),

  listAgentSkills: (agentId: string) =>
    request<{ skills: Skill[] }>(`/admin/agents/${agentId}/skills`),

  createAgentSkill: (agentId: string, skill: SkillInput) =>
    request<Skill>(`/admin/agents/${agentId}/skills`, { method: "POST", body: JSON.stringify(skill) }),

  getAgentSkill: (agentId: string, skillId: string) =>
    request<Skill>(`/admin/agents/${agentId}/skills/${skillId}`),

  updateAgentSkill: (agentId: string, skillId: string, skill: SkillInput) =>
    request<Skill>(`/admin/agents/${agentId}/skills/${skillId}`, {
      method: "PUT",
      body: JSON.stringify(skill),
    }),

  deleteAgentSkill: (agentId: string, skillId: string) =>
    request<void>(`/admin/agents/${agentId}/skills/${skillId}`, { method: "DELETE" }),

  listAgentTechStacks: (agentId: string) =>
    request<{ tech_stacks: TechStack[]; count: number }>(`/admin/agents/${agentId}/tech-stacks`),

  createAgentTechStack: (agentId: string, techStack: TechStackInput) =>
    request<TechStack>(`/admin/agents/${agentId}/tech-stacks`, {
      method: "POST",
      body: JSON.stringify(techStack),
    }),

  updateAgentTechStack: (agentId: string, techStackId: string, techStack: TechStackPatch) =>
    request<TechStack>(`/admin/agents/${agentId}/tech-stacks/${techStackId}`, {
      method: "PUT",
      body: JSON.stringify(techStack),
    }),

  deleteAgentTechStack: (agentId: string, techStackId: string) =>
    request<void>(`/admin/agents/${agentId}/tech-stacks/${techStackId}`, { method: "DELETE" }),

  listAgents: () => request<{ agents: Agent[]; seeding?: boolean }>("/admin/agents"),

  createAgent: (agent: AgentInput) =>
    request<Agent>("/admin/agents", { method: "POST", body: JSON.stringify(agent) }),

  getAgent: (id: string) => request<Agent>(`/admin/agents/${id}`),

  updateAgent: (id: string, agent: AgentInput) =>
    request<Agent>(`/admin/agents/${id}`, { method: "PUT", body: JSON.stringify(agent) }),

  deleteAgent: (id: string) => request<void>(`/admin/agents/${id}`, { method: "DELETE" }),

  getCatalogStatus: () =>
    request<{ configured: boolean; state?: CatalogSyncState; progress?: CatalogSyncProgress }>("/v1/catalog/status"),

  // 202 with running=true when a sync is already under way: it is not queued, follow its progress instead.
  syncCatalog: () =>
    request<{ result?: CatalogSyncResult; state?: CatalogSyncState; running?: boolean; progress?: CatalogSyncProgress }>(
      "/v1/catalog/sync",
      { method: "POST" },
    ),

  listCatalogPending: () => request<{ items: CatalogPending[]; count: number }>("/v1/catalog/pending"),

  dismissCatalogPending: (id: string) =>
    request<void>(`/v1/catalog/pending/${id}`, { method: "DELETE" }),

  applyCatalogPending: (id: string) =>
    request<void>(`/v1/catalog/pending/${id}/apply`, { method: "POST" }),

  listAgentTemplates: () => request<{ templates: AgentTemplate[] }>("/admin/agent-templates"),

  createAgentFromTemplate: (templateId: string, overrides?: Partial<AgentInput>) =>
    request<Agent>(`/admin/agents?template_id=${encodeURIComponent(templateId)}`, {
      method: "POST",
      body: JSON.stringify(overrides ?? {}),
    }),

  saveAgentAsTemplate: (agentId: string) =>
    request<AgentTemplate>(`/admin/agents/${agentId}/template`, { method: "POST" }),

  listAgentRules: (agentId: string) =>
    request<{ orchestrator_rules: OrchestratorRule[] }>(`/admin/agents/${agentId}/rules`),

  createAgentRule: (agentId: string, rule: OrchestratorRuleInput) =>
    request<OrchestratorRule>(`/admin/agents/${agentId}/rules`, {
      method: "POST",
      body: JSON.stringify(rule),
    }),

  getAgentRule: (agentId: string, ruleId: string) =>
    request<OrchestratorRule>(`/admin/agents/${agentId}/rules/${ruleId}`),

  updateAgentRule: (agentId: string, ruleId: string, rule: OrchestratorRuleInput) =>
    request<OrchestratorRule>(`/admin/agents/${agentId}/rules/${ruleId}`, {
      method: "PUT",
      body: JSON.stringify(rule),
    }),

  deleteAgentRule: (agentId: string, ruleId: string) =>
    request<void>(`/admin/agents/${agentId}/rules/${ruleId}`, { method: "DELETE" }),

  listKPIMetrics: () => request<{ metrics: KPIMetricInfo[] }>("/v1/kpi-metrics"),

  listAgentKPIs: (agentId: string) => request<{ kpis: AgentKPI[] }>(`/admin/agents/${agentId}/kpis`),

  createAgentKPI: (agentId: string, kpi: CreateKPIInput) =>
    request<AgentKPI>(`/admin/agents/${agentId}/kpis`, { method: "POST", body: JSON.stringify(kpi) }),

  updateAgentKPI: (agentId: string, kpiId: string, kpi: CreateKPIInput) =>
    request<AgentKPI>(`/admin/agents/${agentId}/kpis/${kpiId}`, { method: "PUT", body: JSON.stringify(kpi) }),

  deleteAgentKPI: (agentId: string, kpiId: string) =>
    request<void>(`/admin/agents/${agentId}/kpis/${kpiId}`, { method: "DELETE" }),

  getAgentPerformance: (agentId: string) =>
    request<AgentPerformance>(`/v1/agents/${agentId}/performance`),

  listAgentEvolutionEvents: (agentId: string, limit = 50) =>
    request<{ events: EvolutionEvent[] }>(`/v1/agents/${agentId}/evolution-events?limit=${limit}`),

  listAgentReflections: (agentId: string, limit = 20) =>
    request<{ reflections: AgentReflection[] }>(`/v1/agents/${agentId}/reflections?limit=${limit}`),

  reflectNow: (agentId: string) =>
    request<AgentReflection>(`/v1/agents/${agentId}/reflect`, { method: "POST" }),

  listGoldenTasks: (agentId: string) =>
    request<{ golden_tasks: GoldenTask[] }>(`/admin/agents/${agentId}/golden-tasks`),

  createGoldenTask: (agentId: string, task: GoldenTaskInput) =>
    request<GoldenTask>(`/admin/agents/${agentId}/golden-tasks`, { method: "POST", body: JSON.stringify(task) }),

  updateGoldenTask: (agentId: string, goldenId: string, task: GoldenTaskInput) =>
    request<GoldenTask>(`/admin/agents/${agentId}/golden-tasks/${goldenId}`, {
      method: "PUT",
      body: JSON.stringify(task),
    }),

  deleteGoldenTask: (agentId: string, goldenId: string) =>
    request<void>(`/admin/agents/${agentId}/golden-tasks/${goldenId}`, { method: "DELETE" }),

  listAgentMemories: (
    agentId: string,
    scope: "agent" | "all" = "agent",
    filter: MemoryScopeFilter = {},
  ) => {
    const params = memoryScopeParams(filter);
    params.set("scope", scope);
    return request<{ memories: AgentMemory[] }>(`/v1/agents/${agentId}/memories?${params}`);
  },

  createAgentMemory: (agentId: string, body: MemoryInput) =>
    request<AgentMemory>(`/v1/agents/${agentId}/memories`, {
      method: "POST",
      body: JSON.stringify(body),
    }),

  updateAgentMemory: (agentId: string, memoryId: string, body: MemoryInput) =>
    request<AgentMemory>(`/v1/agents/${agentId}/memories/${memoryId}`, {
      method: "PUT",
      body: JSON.stringify(body),
    }),

  deleteAgentMemory: (agentId: string, memoryId: string) =>
    request<void>(`/v1/agents/${agentId}/memories/${memoryId}`, { method: "DELETE" }),

  listSharedMemories: (filter: MemoryScopeFilter = {}) =>
    request<{ memories: AgentMemory[] }>(`/v1/memories/shared?${memoryScopeParams(filter)}`),

  createSharedMemory: (body: MemoryInput) =>
    request<AgentMemory>("/v1/memories/shared", {
      method: "POST",
      body: JSON.stringify(body),
    }),

  updateSharedMemory: (memoryId: string, body: MemoryInput) =>
    request<AgentMemory>(`/v1/memories/shared/${memoryId}`, {
      method: "PUT",
      body: JSON.stringify(body),
    }),

  deleteSharedMemory: (memoryId: string) =>
    request<void>(`/v1/memories/shared/${memoryId}`, { method: "DELETE" }),

  planSharedMemoryPromotion: () =>
    request<MemoryPromotionPlan>("/v1/memories/shared/promote/plan", { method: "POST" }),

  // With candidates, exactly those are written; without, the server plans and
  // applies everything (the pre-approval behaviour).
  promoteSharedMemories: (candidates?: MemoryPromotionCandidate[]) =>
    request<MemoryPromotionResult>("/v1/memories/shared/promote", {
      method: "POST",
      ...(candidates ? { body: JSON.stringify({ candidates }) } : {}),
    }),

  listMCPServers: () => request<MCPServerListResponse>("/admin/mcp-servers"),

  createMCPServer: (server: MCPServerCreateInput) =>
    request<MCPServer>("/admin/mcp-servers", { method: "POST", body: JSON.stringify(server) }),

  updateMCPServer: (id: string, server: MCPServerUpdateInput) =>
    request<MCPServer>(`/admin/mcp-servers/${id}`, { method: "PUT", body: JSON.stringify(server) }),

  deleteMCPServer: (id: string) =>
    request<void>(`/admin/mcp-servers/${encodeURIComponent(id)}`, { method: "DELETE" }),

  startMCPOAuth: (id: string, input: MCPOAuthStartInput = {}) =>
    request<MCPOAuthStart>(`/v1/mcp/servers/${encodeURIComponent(id)}/oauth/start`, {
      method: "POST",
      body: JSON.stringify(input),
    }),

  disconnectMCPOAuth: (id: string) =>
    request<void>(`/v1/mcp/servers/${encodeURIComponent(id)}/oauth/disconnect`, { method: "POST" }),

  listRepositories: () => request<{ repositories: Repository[] }>("/v1/repositories"),

  listProjects: () =>
    request<{ repositories: Repository[] }>("/v1/repositories").then((d) => ({
      projects: d.repositories,
    })),

  openRepository: (rootPath: string, description?: string, projectIds?: string[]) =>
    request<Repository>("/v1/repositories/open", {
      method: "POST",
      body: JSON.stringify({ root_path: rootPath, description, project_ids: projectIds }),
    }),

  openProject: (rootPath: string, description: string) => api.openRepository(rootPath, description),

  createRepository: (
    name: string,
    parentDir: string,
    description?: string,
    projectIds?: string[],
    owner?: string,
  ) =>
    request<Repository>("/v1/repositories", {
      method: "POST",
      body: JSON.stringify({ name, parent_dir: parentDir, description, project_ids: projectIds, owner }),
    }),

  createNewRepository: (body: NewRepositoryRequest) =>
    request<NewRepositoryResponse>("/v1/repositories/new", {
      method: "POST",
      body: JSON.stringify(body),
    }),

  createProject: (name: string, parentDir: string, description: string) =>
    api.createRepository(name, parentDir, description),

  getRepository: (id: string) => request<Repository>(`/v1/repositories/${id}`),

  /** Browses a repository's real directory tree (repo-relative, root when
   * `path` is omitted) — the folder picker behind manually adding a monorepo
   * sub-project. */
  listRepositoryDirectories: (id: string, path?: string) =>
    request<RepositoryDirectoryListing>(
      `/v1/repositories/${id}/directories${path ? `?path=${encodeURIComponent(path)}` : ""}`,
    ),

  /**
   * Fetch a registered repository's code onto this machine,
   * from the remote already on its record, into this runtime's own workspace.
   *
   * Returns as soon as the clone has STARTED (202) — the returned repository
   * carries `git_restore.status === "running"`; poll `getRepository` until it
   * settles. A refusal (folder already there, something else in the way, no
   * remote) is a 400 whose message is the reason and can be shown as-is.
   */
  restoreRepositoryWorkingCopy: (id: string) =>
    request<Repository>(`/v1/repositories/${id}/restore`, { method: "POST" }),

  getProject: (id: string) => api.getRepository(id),

  // NOTE: name and description are applied unconditionally by the backend —
  // an omitted description clears the stored one. Callers that only mean to
  // change one field must echo the others back.
  updateRepository: (
    id: string,
    data: {
      name?: string;
      description?: string;
      verify_command?: string;
      build_command?: string;
      test_command?: string;
      require_human_review?: boolean;
      automation_tests?: boolean;
      docs?: RepositoryDocs;
      release_engine?: ReleaseEngine;
    },
  ) =>
    request<Repository>(`/v1/repositories/${id}`, {
      method: "PATCH",
      body: JSON.stringify(data),
    }),

  createRepoDocTask: (id: string, kind: RepoDocKind, opts?: { subProjectPath?: string; path?: string }) => {
    const params = new URLSearchParams();
    if (opts?.subProjectPath) params.set("sub_project_path", opts.subProjectPath);
    if (opts?.path) params.set("path", opts.path);
    const qs = params.toString();
    return request<BoardTask>(`/v1/repositories/${id}/docs/${kind}/setup-task${qs ? `?${qs}` : ""}`, { method: "POST" });
  },

  /** Kicks off one docs-setup task that writes/refreshes several reference
   * docs (per component, by component_id) in a single PR, unlike
   * createRepoDocTask which is one doc at a time. */
  createRepoDocsBundleTask: (
    repositoryId: string,
    items: Array<{ kind: RepoDocKind; sub_project_path?: string; component_id?: string; path?: string }>,
  ) =>
    request<{ task_id: string }>(`/v1/repositories/${repositoryId}/docs/setup-task`, {
      method: "POST",
      body: JSON.stringify({ items }),
    }),

  getRepoDocsTask: (repositoryId: string) =>
    request<RepoDocsTaskStatus>(`/v1/repositories/${repositoryId}/docs/task`),

  mergeRepoDocsTask: (repositoryId: string) =>
    request<{ merged: boolean }>(`/v1/repositories/${repositoryId}/docs/task/merge`, { method: "POST" }),

  updateProject: (id: string, data: { name?: string; description?: string }) =>
    api.updateRepository(id, data),

  createWorkflowSetupTask: (id: string) =>
    request<BoardTask>(`/v1/repositories/${id}/pipeline/setup-task`, { method: "POST" }),

  getWorkflowSetupTask: (id: string) =>
    request<{ task: BoardTask | null }>(`/v1/repositories/${id}/pipeline/setup-task`),

  getRepositoryReadiness: (repositoryId: string) =>
    request<RepositoryReadiness>(`/v1/repositories/${repositoryId}/readiness`),

  runReadinessStep: (repositoryId: string, step: ReadinessStepId, approve: boolean) =>
    request<ReadinessRunResult>(`/v1/repositories/${repositoryId}/readiness/steps/${step}/run`, {
      method: "POST",
      body: JSON.stringify({ approve }),
    }),

  runReadinessAll: (repositoryId: string, approveTasks: number) =>
    request<{ results: ReadinessRunResult[] }>(`/v1/repositories/${repositoryId}/readiness/run-all`, {
      method: "POST",
      body: JSON.stringify({ approve_tasks: approveTasks }),
    }),

  setReadinessStepSkipped: (repositoryId: string, step: ReadinessStepId, skipped: boolean) =>
    request<RepositoryReadiness>(`/v1/repositories/${repositoryId}/readiness/steps/${step}`, {
      method: "PUT",
      body: JSON.stringify({ skipped }),
    }),

  setReadinessDismissed: (repositoryId: string, dismissed: boolean) =>
    request<RepositoryReadiness>(`/v1/repositories/${repositoryId}/readiness`, {
      method: "PUT",
      body: JSON.stringify({ dismissed }),
    }),

  saveStoreCredential: (provider: StoreCredentialProvider, data: Record<string, string>) =>
    request<void>(`/v1/store/credentials/${provider}`, {
      method: "PUT",
      body: JSON.stringify({ data }),
    }),

  listStoreCredentials: () => request<StoreCredentialView[]>("/v1/store/credentials"),

  deleteStoreCredential: (provider: StoreCredentialProvider) =>
    request<void>(`/v1/store/credentials/${provider}`, { method: "DELETE" }),

  listStoreApps: (id: string) => request<MobileStoreApp[]>(`/v1/repositories/${id}/store/apps`),

  listStoreCredentialApps: (provider: StoreCredentialProvider) =>
    request<StoreAppListing>(`/v1/store/credentials/${provider}/apps`),

  linkStoreApp: (id: string, platform: MobileStorePlatform, app: StoreAppRef) =>
    request<MobileStoreApp>(`/v1/repositories/${id}/store/apps/${platform}/link`, {
      method: "PUT",
      body: JSON.stringify({ identifier: app.identifier, store_app_id: app.store_app_id, name: app.name }),
    }),

  storeAppTracks: (id: string, platform: MobileStorePlatform) =>
    request<StoreTracks>(`/v1/repositories/${id}/store/apps/${platform}/tracks`),

  promoteStoreChannel: (
    id: string,
    platform: MobileStorePlatform,
    from: StoreChannel,
    to: StoreChannel,
    confirm?: string,
    /** Android into production only: the staged rollout's share, (0, 1]. Left out, everyone. */
    userFraction?: number,
  ) =>
    request<void>(`/v1/repositories/${id}/store/apps/${platform}/promote`, {
      method: "POST",
      body: JSON.stringify({ from, to, confirm: confirm ?? "", ...(userFraction !== undefined ? { user_fraction: userFraction } : {}) }),
    }),

  startStoreBuild: (id: string, platform: MobileStorePlatform, engine?: ReleaseEngine) =>
    request<BuildStart>(`/v1/repositories/${id}/store/apps/${platform}/build`, {
      method: "POST",
      body: JSON.stringify({ engine: engine ?? "" }),
    }),

  verifyStoreOnboarding: (id: string, platform: MobileStorePlatform) =>
    request<MobileStoreApp>(`/v1/repositories/${id}/store/apps/${platform}/verify`, {
      method: "POST",
    }),

  // Newest first. The server answers a bare array, null when there is none.
  listStoreTestBuilds: async (
    id: string,
    opts: { platform?: MobileStorePlatform; taskId?: string; limit?: number } = {},
  ): Promise<StoreTestBuild[]> => {
    const qs = new URLSearchParams();
    if (opts.platform) qs.set("platform", opts.platform);
    if (opts.taskId) qs.set("task_id", opts.taskId);
    if (opts.limit) qs.set("limit", String(opts.limit));
    const suffix = qs.toString();
    const builds = await request<StoreTestBuild[] | null>(
      `/v1/repositories/${id}/store/test-builds${suffix ? `?${suffix}` : ""}`,
    );
    return builds ?? [];
  },

  /** No task_id builds the default branch; no platforms builds every linked app. */
  startStoreTestBuilds: (id: string, body: { task_id?: string; platforms?: MobileStorePlatform[] }) =>
    request<StoreTestBuildStart>(`/v1/repositories/${id}/store/test-builds`, {
      method: "POST",
      body: JSON.stringify(body),
    }),

  getStoreTestBuild: (id: string, buildId: string) =>
    request<StoreTestBuild>(`/v1/repositories/${id}/store/test-builds/${buildId}`),

  /** iOS: an external group also submits the build to Beta App Review. Android: track names. */
  openStoreTestBuild: (id: string, buildId: string, groups: string[]) =>
    request<StoreTestBuild>(`/v1/repositories/${id}/store/test-builds/${buildId}/open`, {
      method: "POST",
      body: JSON.stringify({ groups }),
    }),

  closeStoreTestBuild: (id: string, buildId: string, groups: string[]) =>
    request<StoreTestBuild>(`/v1/repositories/${id}/store/test-builds/${buildId}/close`, {
      method: "POST",
      body: JSON.stringify({ groups }),
    }),

  answerStoreTestBuildCompliance: (id: string, buildId: string, usesNonExemptEncryption: boolean) =>
    request<StoreTestBuild>(`/v1/repositories/${id}/store/test-builds/${buildId}/export-compliance`, {
      method: "POST",
      body: JSON.stringify({ uses_non_exempt_encryption: usesNonExemptEncryption }),
    }),

  listStoreTestGroups: async (id: string, platform: MobileStorePlatform): Promise<StoreTestGroup[]> =>
    (await request<StoreTestGroup[] | null>(`/v1/repositories/${id}/store/apps/${platform}/test-groups`)) ?? [],

  createStoreTestGroup: (id: string, platform: MobileStorePlatform, body: { name: string; internal: boolean }) =>
    request<StoreTestGroup>(`/v1/repositories/${id}/store/apps/${platform}/test-groups`, {
      method: "POST",
      body: JSON.stringify(body),
    }),

  /** The full set a new task build opens to once ready; [] opens it to none. */
  setStoreTestAutoGroups: (id: string, platform: MobileStorePlatform, groups: string[]) =>
    request<void>(`/v1/repositories/${id}/store/apps/${platform}/test-groups/auto`, {
      method: "PUT",
      body: JSON.stringify({ groups }),
    }),

  listStoreTestGroupTesters: async (id: string, groupId: string): Promise<StoreTester[]> =>
    (await request<StoreTester[] | null>(`/v1/repositories/${id}/store/test-groups/${groupId}/testers`)) ?? [],

  addStoreTestGroupTester: (
    id: string,
    groupId: string,
    body: { email: string; first_name: string; last_name: string },
  ) =>
    request<StoreTester>(`/v1/repositories/${id}/store/test-groups/${groupId}/testers`, {
      method: "POST",
      body: JSON.stringify(body),
    }),

  removeStoreTestGroupTester: (id: string, groupId: string, testerId: string) =>
    request<void>(`/v1/repositories/${id}/store/test-groups/${groupId}/testers/${testerId}`, {
      method: "DELETE",
    }),

  /** This machine's simulators and emulators; 409 when it has none. */
  listSimulatorDevices: async (): Promise<SimulatorDevice[]> =>
    (await request<SimulatorDevice[] | null>("/v1/simulator/devices")) ?? [],

  startSimulatorRun: (id: string, taskId: string, body: { platform: MobileStorePlatform; device_id: string }) =>
    request<SimulatorRun>(`/v1/repositories/${id}/tasks/${taskId}/simulator-run`, {
      method: "POST",
      body: JSON.stringify(body),
    }),

  /** null when the task has not been run on a simulator (the server's 404). */
  getSimulatorRun: async (id: string, taskId: string): Promise<SimulatorRun | null> => {
    try {
      return await request<SimulatorRun>(`/v1/repositories/${id}/tasks/${taskId}/simulator-run`);
    } catch (e) {
      if (e instanceof ApiError && e.status === 404) return null;
      throw e;
    }
  },

  // Operations console: deploy matrix, run history, dispatch/rollback, audit
  // log, and cross-repository store app actions.
  getDeployMatrix: () => request<MatrixView>("/v1/operations/deployments"),

  // GET /v1/repositories/:id/deploy/:env/runs returns the run list as a bare
  // JSON array (handler_deployops.go ListDeployRuns: `c.JSON(runs)`), not the
  // `{runs: [...]}` envelope — matched here accordingly.
  listDeployRuns: (id: string, env: DeployEnv, limit = 20) =>
    request<DeploymentRun[] | null>(
      `/v1/repositories/${id}/deploy/${env}/runs?limit=${limit}`),

  dispatchDeploy: (id: string, env: DeployEnv, body: { ref?: string; confirm?: string }) =>
    request<void>(`/v1/repositories/${id}/deploy/${env}/dispatch`, {
      method: "POST",
      body: JSON.stringify(body),
    }),

  rollbackDeploy: (id: string, env: DeployEnv, confirm: string) =>
    request<void>(`/v1/repositories/${id}/deploy/${env}/rollback`, {
      method: "POST",
      body: JSON.stringify({ confirm }),
    }),

  // GET /v1/operations/audit returns a bare JSON array (handler_deployops.go
  // ListOpsAudit: `c.JSON(entries)`), not `{entries: [...]}`.
  listOpsAudit: (repositoryId?: string, limit = 50) =>
    request<OpsAuditEntry[] | null>(
      `/v1/operations/audit?limit=${limit}${repositoryId ? `&repository_id=${repositoryId}` : ""}`),

  listAllStoreApps: () => request<StoreAppView[] | null>("/v1/operations/apps"),

  submitIOS: (id: string, confirm: string) =>
    request<void>(`/v1/repositories/${id}/store/apps/ios/submit`, {
      method: "POST", body: JSON.stringify({ confirm }),
    }),

  releaseIOS: (id: string, confirm: string) =>
    request<void>(`/v1/repositories/${id}/store/apps/ios/release`, {
      method: "POST", body: JSON.stringify({ confirm }),
    }),

  promoteAndroid: (id: string, body: { to_track: string; user_fraction: number; confirm?: string }) =>
    request<void>(`/v1/repositories/${id}/store/apps/android/promote`, {
      method: "POST", body: JSON.stringify(body),
    }),

  /** userFraction in (0, 1]; 1 completes the rollout and needs `confirm`. */
  setAndroidRollout: (id: string, userFraction: number, confirm?: string) =>
    request<void>(`/v1/repositories/${id}/store/apps/android/rollout`, {
      method: "POST", body: JSON.stringify({ user_fraction: userFraction, ...(confirm !== undefined ? { confirm } : {}) }),
    }),

  haltAndroid: (id: string, confirm: string) =>
    request<void>(`/v1/repositories/${id}/store/apps/android/halt`, {
      method: "POST", body: JSON.stringify({ confirm }),
    }),

  resumeAndroid: (id: string) =>
    request<void>(`/v1/repositories/${id}/store/apps/android/resume`, { method: "POST" }),

  // Newest last_seen first; `limit` defaults to 100 and the server reads
  // anything above 500 as 100.
  listIncidents: (params?: { repositoryId?: string; env?: string; status?: string; limit?: number }) => {
    const query = new URLSearchParams();
    if (params?.repositoryId) query.set("repository_id", params.repositoryId);
    if (params?.env) query.set("env", params.env);
    if (params?.status) query.set("status", params.status);
    if (params?.limit) query.set("limit", String(params.limit));
    const qs = query.toString();
    return request<{ incidents: Incident[] | null; count: number }>(
      `/v1/incidents${qs ? `?${qs}` : ""}`);
  },

  getIncident: (incidentId: string) => request<Incident>(`/v1/incidents/${incidentId}`),

  triageIncident: (incidentId: string) =>
    request<Incident>(`/v1/incidents/${incidentId}/triage`, { method: "POST" }),

  resolveIncident: (incidentId: string, note?: string) =>
    request<Incident>(`/v1/incidents/${incidentId}/resolve`, {
      method: "POST",
      body: JSON.stringify({ note: note ?? "" }),
    }),

  ignoreIncident: (incidentId: string, note?: string) =>
    request<Incident>(`/v1/incidents/${incidentId}/ignore`, {
      method: "POST",
      body: JSON.stringify({ note: note ?? "" }),
    }),

  // 400 with the server's reason (an empty summary, an unknown incident).
  proposeIncidentRemedy: (incidentId: string, remedy: IncidentRemedyInput) =>
    request<Incident>(`/v1/incidents/${incidentId}/remedy`, {
      method: "POST",
      body: JSON.stringify(remedy),
    }),

  listAlertTokens: (repositoryId: string) =>
    request<{ tokens: AlertToken[] | null }>(`/v1/repositories/${repositoryId}/alert-tokens`),

  // The answer holds the plaintext token: show it once, never cache it.
  createAlertToken: (repositoryId: string, input: AlertTokenInput) =>
    request<CreatedAlertToken>(`/v1/repositories/${repositoryId}/alert-tokens`, {
      method: "POST",
      body: JSON.stringify(input),
    }),

  deleteAlertToken: (repositoryId: string, tokenId: string) =>
    request<void>(`/v1/repositories/${repositoryId}/alert-tokens/${tokenId}`, { method: "DELETE" }),

  deleteRepository: (id: string) =>
    request<void>(`/v1/repositories/${id}`, { method: "DELETE" }),

  deleteProject: (id: string) => api.deleteRepository(id),

  setRepositoryProjects: (id: string, projectIds: string[]) =>
    request<Repository>(`/v1/repositories/${id}/projects`, {
      method: "PUT",
      body: JSON.stringify({ project_ids: projectIds }),
    }),

  getRepositoryIndexStatus: (repositoryId: string) =>
    request<WorkspaceIndex>(`/v1/repositories/${repositoryId}/index/status`),

  getProjectIndexStatus: (repositoryId: string) => api.getRepositoryIndexStatus(repositoryId),

  reindexRepository: (repositoryId: string) =>
    request<void>(`/v1/repositories/${repositoryId}/index`, { method: "POST" }),

  setupRepositoryWebhook: (repositoryId: string) =>
    request<Repository>(`/v1/repositories/${repositoryId}/webhook`, { method: "POST" }),

  searchRepositoryIndex: (repositoryId: string, query: string, topK = 10) =>
    request<{ results: WorkspaceChunk[]; count: number }>(
      `/v1/repositories/${repositoryId}/index/search`,
      { method: "POST", body: JSON.stringify({ query, top_k: topK }) },
    ),

  stopRepositoryIndex: (repositoryId: string) =>
    request<{ stopped: boolean }>(`/v1/repositories/${repositoryId}/index`, { method: "DELETE" }),
  reindexProject: (repositoryId: string) => api.reindexRepository(repositoryId),

  getEmbeddingMapSources: () => request<EmbeddingMapSources>("/v1/embedding-map/sources"),

  getEmbeddingMap: (params: {
    source: EmbeddingMapSource;
    repositoryId?: string;
    limit?: number;
    dims?: number;
  }) => {
    const query = new URLSearchParams({ source: params.source });
    if (params.repositoryId) query.set("repository_id", params.repositoryId);
    if (params.limit) query.set("limit", String(params.limit));
    if (params.dims) query.set("dims", String(params.dims));
    return request<EmbeddingMapResponse>(`/v1/embedding-map?${query.toString()}`);
  },

  locateEmbeddingMapChunks: (repositoryId: string, anchorIds: string[], chunkIds: string[]) =>
    request<{ locations: EmbeddingMapLocation[] }>("/v1/embedding-map/locate", {
      method: "POST",
      body: JSON.stringify({ repository_id: repositoryId, anchor_ids: anchorIds, chunk_ids: chunkIds }),
    }),

  listRepositoryTasks: (repositoryId: string) =>
    request<{ tasks: BoardTask[] }>(`/v1/repositories/${repositoryId}/tasks`),

  listProjectTasks: (repositoryId: string) => api.listRepositoryTasks(repositoryId),

  createRepositoryTask: (repositoryId: string, data: CreateBoardTaskInput) =>
    request<BoardTask>(`/v1/repositories/${repositoryId}/tasks`, {
      method: "POST",
      body: JSON.stringify(data),
    }),

  createProjectTask: (
    repositoryId: string,
    data: { title: string; description?: string; column?: TaskColumn },
  ) => api.createRepositoryTask(repositoryId, data),

  updateRepositoryTask: (repositoryId: string, taskId: string, data: UpdateBoardTaskInput) =>
    request<BoardTask>(`/v1/repositories/${repositoryId}/tasks/${taskId}`, {
      method: "PATCH",
      body: JSON.stringify(data),
    }),

  updateProjectTask: (repositoryId: string, taskId: string, data: UpdateBoardTaskInput) =>
    api.updateRepositoryTask(repositoryId, taskId, data),

  deleteRepositoryTask: (repositoryId: string, taskId: string) =>
    request<void>(`/v1/repositories/${repositoryId}/tasks/${taskId}`, { method: "DELETE" }),

  deleteProjectTask: (repositoryId: string, taskId: string) =>
    api.deleteRepositoryTask(repositoryId, taskId),

  // No body: the confirmation IS the human clicking the button after the
  // dialog asked "did you do these steps?".
  listEnvRequirements: (repositoryId: string) =>
    request<{ targets: ComponentEnvStatus[] }>(`/v1/repositories/${repositoryId}/env-requirements`),

  /** Secrets go straight to the provider; the response never echoes them. An empty vars list re-checks. */
  applyEnvRequirements: (repositoryId: string, componentId: string, vars: EnvInput[]) =>
    request<ComponentEnvStatus>(`/v1/repositories/${repositoryId}/env-requirements/apply`, {
      method: "POST",
      body: JSON.stringify({ component_id: componentId, vars }),
    }),

  redeployForEnvRequirements: (repositoryId: string, componentId: string) =>
    request<CloudDeployment>(`/v1/repositories/${repositoryId}/env-requirements/redeploy`, {
      method: "POST",
      body: JSON.stringify({ component_id: componentId }),
    }),

  confirmBeforeDeploy: (repositoryId: string, taskId: string) =>
    request<BoardTask>(`/v1/repositories/${repositoryId}/tasks/${taskId}/before-deploy/confirm`, {
      method: "POST",
    }),

  listTaskDocuments: (repositoryId: string, taskId: string) =>
    request<{ documents: TaskDocument[] }>(
      `/v1/repositories/${repositoryId}/tasks/${taskId}/documents`,
    ),

  createTaskDocument: (repositoryId: string, taskId: string, data: CreateTaskDocumentInput) =>
    request<TaskDocument>(`/v1/repositories/${repositoryId}/tasks/${taskId}/documents`, {
      method: "POST",
      body: JSON.stringify(data),
    }),

  updateTaskDocument: (
    repositoryId: string,
    taskId: string,
    docId: string,
    data: UpdateTaskDocumentInput,
  ) =>
    request<TaskDocument>(
      `/v1/repositories/${repositoryId}/tasks/${taskId}/documents/${docId}`,
      { method: "PATCH", body: JSON.stringify(data) },
    ),

  deleteTaskDocument: (repositoryId: string, taskId: string, docId: string) =>
    request<void>(`/v1/repositories/${repositoryId}/tasks/${taskId}/documents/${docId}`, {
      method: "DELETE",
    }),

  listTaskAnnotations: (repositoryId: string, taskId: string, documentId?: string) => {
    const query = documentId ? `?document_id=${encodeURIComponent(documentId)}` : "";
    return request<{ annotations: TaskAnnotation[] | null }>(
      `/v1/repositories/${repositoryId}/tasks/${taskId}/annotations${query}`,
    );
  },

  createTaskAnnotation: (repositoryId: string, taskId: string, docId: string, data: CreateTaskAnnotationInput) =>
    request<TaskAnnotation>(`/v1/repositories/${repositoryId}/tasks/${taskId}/documents/${docId}/annotations`, {
      method: "POST",
      body: JSON.stringify(data),
    }),

  updateTaskAnnotation: (
    repositoryId: string,
    taskId: string,
    annotationId: string,
    data: UpdateTaskAnnotationInput,
  ) =>
    request<TaskAnnotation>(`/v1/repositories/${repositoryId}/tasks/${taskId}/annotations/${annotationId}`, {
      method: "PATCH",
      body: JSON.stringify(data),
    }),

  deleteTaskAnnotation: (repositoryId: string, taskId: string, annotationId: string) =>
    request<void>(`/v1/repositories/${repositoryId}/tasks/${taskId}/annotations/${annotationId}`, {
      method: "DELETE",
    }),

  // Sends every open annotation of the task at once: they become `submitted`,
  // one summary comment is posted and the task moves to need_revision.
  submitTaskAnnotations: (repositoryId: string, taskId: string, note?: string) =>
    request<SubmitTaskAnnotationsResult>(`/v1/repositories/${repositoryId}/tasks/${taskId}/annotations/submit`, {
      method: "POST",
      body: JSON.stringify(note?.trim() ? { note: note.trim() } : {}),
    }),

  listTaskQuestions: (repositoryId: string, taskId: string) =>
    request<{ questions: TaskQuestion[] | null }>(`/v1/repositories/${repositoryId}/tasks/${taskId}/questions`),

  // Allowed only while the task is blocked on analysis_questions or sitting in
  // analiz_review (409 otherwise); an empty answer reopens the question.
  answerTaskQuestion: (repositoryId: string, taskId: string, questionId: string, answer: string) =>
    request<{ question: TaskQuestion }>(
      `/v1/repositories/${repositoryId}/tasks/${taskId}/questions/${questionId}`,
      { method: "PATCH", body: JSON.stringify({ answer }) },
    ),

  // Sends every answered-but-unsubmitted question, clears the block and
  // re-dispatches the task; 422 if a pending blocking question is unanswered.
  submitTaskQuestions: (repositoryId: string, taskId: string) =>
    request<SubmitTaskQuestionsResult>(`/v1/repositories/${repositoryId}/tasks/${taskId}/questions/submit`, {
      method: "POST",
      body: JSON.stringify({}),
    }),

  listAcceptanceCriteria: (repositoryId: string, taskId: string) =>
    request<{ items: AcceptanceCriterion[] }>(
      `/v1/repositories/${repositoryId}/tasks/${taskId}/acceptance-criteria`,
    ),

  replaceAcceptanceCriteria: (
    repositoryId: string,
    taskId: string,
    items: AcceptanceCriterionInput[],
  ) =>
    request<{ items: AcceptanceCriterion[] }>(
      `/v1/repositories/${repositoryId}/tasks/${taskId}/acceptance-criteria`,
      { method: "PUT", body: JSON.stringify({ items }) },
    ),

  updateAcceptanceCriterion: (
    repositoryId: string,
    taskId: string,
    criterionId: string,
    completed: boolean,
  ) =>
    request<AcceptanceCriterion>(
      `/v1/repositories/${repositoryId}/tasks/${taskId}/acceptance-criteria/${criterionId}`,
      { method: "PATCH", body: JSON.stringify({ completed }) },
    ),

  // Cancelling is its own call, not a flavour of the tick: it carries a reason,
  // and the server posts that reason as a task comment.
  cancelAcceptanceCriterion: (
    repositoryId: string,
    taskId: string,
    criterionId: string,
    canceled: boolean,
    cancelReason: string,
  ) =>
    request<AcceptanceCriterion>(
      `/v1/repositories/${repositoryId}/tasks/${taskId}/acceptance-criteria/${criterionId}`,
      { method: "PATCH", body: JSON.stringify({ canceled, cancel_reason: cancelReason }) },
    ),

  listTestCases: (repositoryId: string, taskId: string) =>
    request<{ items: TaskTestCase[]; summary: TestCaseSummary }>(
      `/v1/repositories/${repositoryId}/tasks/${taskId}/test-cases`,
    ),

  replaceTestCases: (repositoryId: string, taskId: string, items: TaskTestCaseInput[]) =>
    request<{ items: TaskTestCase[]; summary: TestCaseSummary }>(
      `/v1/repositories/${repositoryId}/tasks/${taskId}/test-cases`,
      { method: "PUT", body: JSON.stringify({ items }) },
    ),

  updateTestCase: (
    repositoryId: string,
    taskId: string,
    testCaseId: string,
    patch: Partial<TaskTestCaseInput>,
  ) =>
    request<TaskTestCase>(
      `/v1/repositories/${repositoryId}/tasks/${taskId}/test-cases/${testCaseId}`,
      { method: "PATCH", body: JSON.stringify(patch) },
    ),

  deleteTestCase: (repositoryId: string, taskId: string, testCaseId: string) =>
    request<void>(`/v1/repositories/${repositoryId}/tasks/${taskId}/test-cases/${testCaseId}`, {
      method: "DELETE",
    }),

  lookupTask: (key: string) =>
    request<BoardTask>(`/v1/tasks/lookup?key=${encodeURIComponent(key)}`),

  listInitiativeProjects: () =>
    request<{ projects: InitiativeProject[] }>("/v1/projects"),

  createInitiativeProject: (data: { name: string; description?: string }) =>
    request<InitiativeProject>("/v1/projects", {
      method: "POST",
      body: JSON.stringify(data),
    }),

  getInitiativeProject: (projectId: string) =>
    request<InitiativeProject>(`/v1/projects/${projectId}`),

  updateInitiativeProject: (
    projectId: string,
    data: { name?: string; description?: string },
  ) =>
    request<InitiativeProject>(`/v1/projects/${projectId}`, {
      method: "PATCH",
      body: JSON.stringify(data),
    }),

  deleteInitiativeProject: (projectId: string) =>
    request<void>(`/v1/projects/${projectId}`, { method: "DELETE" }),

  getWorkspaceConfig: () => request<WorkspaceConfig>("/v1/board/config"),

  getBoardSettings: () => request<BoardSettings>("/v1/board/settings"),

  updateBoardSettings: (keyPrefix: string) =>
    request<BoardSettings>("/v1/board/settings", {
      method: "PUT",
      body: JSON.stringify({ key_prefix: keyPrefix }),
    }),

  listBoardColumns: () =>
    request<{ columns: BoardColumn[] }>("/v1/board/columns"),

  updateBoardColumns: (
    columns: { slug: string; label: string; position: number; is_backlog: boolean }[],
  ) =>
    request<{ columns: BoardColumn[] }>("/v1/board/columns", {
      method: "PUT",
      body: JSON.stringify({ columns }),
    }),

  listBoardMembers: () =>
    request<{ members: BoardMember[] }>("/v1/board/members"),

  setBoardMembers: (agentIds: string[]) =>
    request<void>("/v1/board/members", {
      method: "PUT",
      body: JSON.stringify({ agent_ids: agentIds }),
    }),

  listBoardSubscriptions: () =>
    request<{ subscriptions: BoardSubscription[] }>("/v1/board/subscriptions"),

  setBoardSubscriptions: (
    subscriptions: { agent_id: string; column_slugs: string[] }[],
  ) =>
    request<void>("/v1/board/subscriptions", {
      method: "PUT",
      body: JSON.stringify({ subscriptions }),
    }),

  listActivity: (limit = 50) =>
    request<{ items: ActivityItem[] }>(`/v1/activity?limit=${limit}`),

  getBoardTransitions: () =>
    request<{ transitions: BoardTransition[] }>("/v1/board/transitions"),

  setBoardTransitions: (transitions: BoardTransition[]) =>
    request<void>("/v1/board/transitions", {
      method: "PUT",
      body: JSON.stringify({ transitions }),
    }),

  getAgentSubscriptions: (agentId: string) =>
    request<AgentSubscriptionsResponse>(`/v1/agents/${agentId}/subscriptions`),

  // Detailed form: each column may filter which task types wake the agent
  // (null = every type). Superset of the legacy column_slugs-only PUT.
  setAgentSubscriptions: (agentId: string, subscriptions: AgentColumnSubscription[]) =>
    request<void>(`/v1/agents/${agentId}/subscriptions`, {
      method: "PUT",
      body: JSON.stringify({ subscriptions }),
    }),

  listRoles: () => request<{ roles: Role[] }>("/v1/roles"),

  createRole: (data: CreateRoleInput) =>
    request<Role>("/v1/roles", { method: "POST", body: JSON.stringify(data) }),

  updateRole: (id: string, data: UpdateRoleInput) =>
    request<Role>(`/v1/roles/${id}`, { method: "PUT", body: JSON.stringify(data) }),

  deleteRole: (id: string) => request<void>(`/v1/roles/${id}`, { method: "DELETE" }),

  // 422 (missing_tools, saved:false) is a normal outcome — the caller opens a
  // confirm-and-grant dialog — so this bypasses request()'s throw-on-non-2xx.
  setRoleAssignments: async (id: string, req: SetRoleAssignmentsInput) => {
    const res = await fetchWithTimeout(
      apiUrl(`/v1/roles/${id}/assignments`),
      {
        method: "PUT",
        headers: authHeaders({ "Content-Type": "application/json" }),
        body: JSON.stringify(req),
      },
      WRITE_TIMEOUT_MS,
    );
    if (!res.ok && res.status !== 422) {
      throw await apiErrorFrom(res);
    }
    return (await res.json()) as RoleAssignmentsResult;
  },

  getAgentRoles: (agentId: string) => request<{ roles: AgentRoleRef[] }>(`/v1/agents/${agentId}/roles`),

  setAgentRoles: async (agentId: string, req: SetAgentRolesInput) => {
    const res = await fetchWithTimeout(
      apiUrl(`/v1/agents/${agentId}/roles`),
      {
        method: "PUT",
        headers: authHeaders({ "Content-Type": "application/json" }),
        body: JSON.stringify(req),
      },
      WRITE_TIMEOUT_MS,
    );
    if (!res.ok && res.status !== 422) {
      throw await apiErrorFrom(res);
    }
    return (await res.json()) as AgentRolesResult;
  },

  listRolePurposes: () => request<{ purposes: RolePurposeAssignment[] }>("/v1/role-purposes"),

  setRolePurpose: (purpose: RolePurposeKey, roleId: string | null) =>
    request<void>(`/v1/role-purposes/${purpose}`, {
      method: "PUT",
      body: JSON.stringify({ role_id: roleId }),
    }),

  listTaskTypes: () => request<{ task_types: TaskTypeDef[] }>("/v1/task-types"),

  createTaskType: (data: CreateTaskTypeInput) =>
    request<TaskTypeDef>("/v1/task-types", { method: "POST", body: JSON.stringify(data) }),

  updateTaskType: (key: string, data: UpdateTaskTypeInput) =>
    request<TaskTypeDef>(`/v1/task-types/${key}`, { method: "PUT", body: JSON.stringify(data) }),

  deleteTaskType: (key: string) => request<void>(`/v1/task-types/${key}`, { method: "DELETE" }),

  getTaskTypeWorkflow: (key: string) => request<TaskTypeWorkflow>(`/v1/task-types/${key}/workflow`),

  // 422 with `problems` is a normal outcome (inline per-stage validation),
  // not an error — bypasses request()'s throw-on-non-2xx like the role/agent
  // assignment writes above.
  updateTaskTypeWorkflow: async (key: string, stages: WorkflowStage[]) => {
    const res = await fetchWithTimeout(
      apiUrl(`/v1/task-types/${key}/workflow`),
      {
        method: "PUT",
        headers: authHeaders({ "Content-Type": "application/json" }),
        body: JSON.stringify({ stages }),
      },
      WRITE_TIMEOUT_MS,
    );
    if (!res.ok && res.status !== 422) {
      throw await apiErrorFrom(res);
    }
    return (await res.json()) as UpdateWorkflowResult;
  },

  listWorkflows: () => request<{ workflows: TaskTypeWorkflow[] }>("/v1/workflows"),

  listWorkflowBehaviours: () => request<WorkflowBehavioursResponse>("/v1/workflow/behaviours"),

  listAllTasks: () =>
    request<{ tasks: BoardTask[] }>("/v1/tasks"),

  // The released column in full — the board itself only carries the last week
  // of it. `query` matches the board key, the title or the description.
  listReleasedTasks: (query = "", limit = 100) => {
    const params = new URLSearchParams();
    if (query.trim()) params.set("q", query.trim());
    params.set("limit", String(limit));
    return request<{ tasks: BoardTask[] }>(`/v1/tasks/released?${params.toString()}`);
  },

  listTaskComments: (repositoryId: string, taskId: string) =>
    request<{ comments: TaskComment[] }>(
      `/v1/repositories/${repositoryId}/tasks/${taskId}/comments`,
    ),

  createTaskComment: (repositoryId: string, taskId: string, content: string, attachmentIds?: string[]) =>
    request<TaskComment>(`/v1/repositories/${repositoryId}/tasks/${taskId}/comments`, {
      method: "POST",
      body: JSON.stringify({
        content,
        ...(attachmentIds && attachmentIds.length > 0 ? { attachment_ids: attachmentIds } : {}),
      }),
    }),

  /**
   * Opens (or reuses) the chat thread that discusses this task and the pull
   * request opened for it. The agent it answers with is the one that owns the
   * session, so both ids are needed to reach `/agents/:agentId/chat/:sessionId`.
   */
  openTaskChat: (repositoryId: string, taskId: string, agentId?: string) =>
    request<{ session_id: string; agent_id: string }>(
      `/v1/repositories/${repositoryId}/tasks/${taskId}/chat`,
      { method: "POST", ...(agentId ? { body: JSON.stringify({ agent_id: agentId }) } : {}) },
    ),

  /**
   * Starts (or restarts) the repository's local preview on this task's
   * branch — the same checkout `openTaskChat`'s agent works in, run instead
   * of talked to. Each task runs its own preview, side by side with other
   * tasks' previews of the same repository; starting it again replaces it.
   */
  startLocalPreview: (repositoryId: string, taskId: string) =>
    request<LocalPreview>(
      `/v1/repositories/${repositoryId}/tasks/${taskId}/local-preview/start`,
      { method: "POST" },
    ),

  stopLocalPreview: (repositoryId: string, taskId: string) =>
    request<void>(`/v1/repositories/${repositoryId}/tasks/${taskId}/local-preview/stop`, { method: "POST" }),

  /** The task's own preview; other tasks' previews never show up here. */
  getLocalPreview: (repositoryId: string, taskId: string) =>
    request<{ active: boolean; preview?: LocalPreview }>(
      `/v1/repositories/${repositoryId}/tasks/${taskId}/local-preview`,
    ),

  listTaskAgentRuns: (repositoryId: string, taskId: string) =>
    request<{ runs: TaskAgentRun[] }>(`/v1/repositories/${repositoryId}/tasks/${taskId}/runs`),

  getRunTraceSummary: (repositoryId: string, taskId: string, runId: string) =>
    request<{ recorded: boolean; summary?: RunTraceSummary }>(
      `/v1/repositories/${repositoryId}/tasks/${taskId}/runs/${runId}/trace/summary`,
    ),

  getRunUndoPreview: (repositoryId: string, taskId: string, runId: string) =>
    request<{ preview: RunUndoPreview }>(`/v1/repositories/${repositoryId}/tasks/${taskId}/runs/${runId}/undo/preview`),

  undoRun: (repositoryId: string, taskId: string, runId: string, body: { force_push?: boolean; keep_column?: boolean }) =>
    request<{ result: RunUndoResult }>(`/v1/repositories/${repositoryId}/tasks/${taskId}/runs/${runId}/undo`, {
      method: "POST",
      body: JSON.stringify({ confirm: true, ...body }),
    }),

  proposeRunRollback: (repositoryId: string, taskId: string, runId: string, note: string) =>
    request<{ result: RunRollbackProposalResult }>(
      `/v1/repositories/${repositoryId}/tasks/${taskId}/runs/${runId}/undo/rollback-proposal`,
      { method: "POST", body: JSON.stringify({ confirm: true, note }) },
    ),

  revertRun: (repositoryId: string, taskId: string, runId: string) =>
    request<{ result: RunRevertResult }>(`/v1/repositories/${repositoryId}/tasks/${taskId}/runs/${runId}/undo/revert`, {
      method: "POST",
      body: JSON.stringify({ confirm: true }),
    }),

  listRunTrace: (repositoryId: string, taskId: string, runId: string, after = 0, category?: RunTraceCategory) =>
    request<{ recorded: boolean; events: RunTraceEvent[]; count: number; next_after?: number }>(
      `/v1/repositories/${repositoryId}/tasks/${taskId}/runs/${runId}/trace?limit=500&after=${after}${
        category ? `&category=${category}` : ""
      }`,
    ),

  cancelTaskAgentRun: (repositoryId: string, taskId: string, runId: string, reason?: string) =>
    request<{ run: TaskAgentRun }>(
      `/v1/repositories/${repositoryId}/tasks/${taskId}/runs/${runId}/cancel`,
      {
        method: "POST",
        body: JSON.stringify(reason ? { reason } : {}),
      },
    ),

  /** Returns a brand-new run; the cancelled/failed one stays in the list as history. */
  rerunTaskAgentRun: (repositoryId: string, taskId: string, runId: string) =>
    request<{ run: TaskAgentRun }>(
      `/v1/repositories/${repositoryId}/tasks/${taskId}/runs/${runId}/rerun`,
      { method: "POST" },
    ),

  /**
   * Breaks into a live run with guidance: it stops and the same agent starts
   * again with the message, without blocking the task. Returns the new run.
   */
  interruptTaskAgentRun: (repositoryId: string, taskId: string, runId: string, message: string) =>
    request<{ run: TaskAgentRun }>(
      `/v1/repositories/${repositoryId}/tasks/${taskId}/runs/${runId}/interrupt`,
      { method: "POST", body: JSON.stringify({ message }) },
    ),

  listTaskEvents: (repositoryId: string, taskId: string) =>
    request<{ events: TaskEvent[] }>(`/v1/repositories/${repositoryId}/tasks/${taskId}/events`),

  listTaskReviews: (repositoryId: string, taskId: string) =>
    request<TaskReviews>(`/v1/repositories/${repositoryId}/tasks/${taskId}/reviews`),
  getReviewHistory: (repositoryId: string, taskId: string) =>
    request<ReviewHistory>(`/v1/repositories/${repositoryId}/tasks/${taskId}/review-history`),
  markReviewFlagReviewed: (repositoryId: string, taskId: string, flagId: string) =>
    request<ReviewFlag>(`/v1/repositories/${repositoryId}/tasks/${taskId}/review-flags/${encodeURIComponent(flagId)}/reviewed`, {
      method: "POST",
    }),

  listTaskPipelines: (repositoryId: string, taskId: string) =>
    request<{ pipelines: TaskPipeline[] }>(
      `/v1/repositories/${repositoryId}/tasks/${taskId}/pipelines`),

  getTaskPipeline: (repositoryId: string, taskId: string, pipelineId: string) =>
    request<TaskPipeline>(
      `/v1/repositories/${repositoryId}/tasks/${taskId}/pipelines/${pipelineId}`),

  triggerTaskPipeline: (repositoryId: string, taskId: string) =>
    request<TaskPipeline>(
      `/v1/repositories/${repositoryId}/tasks/${taskId}/pipelines`, { method: "POST" }),

  // ---- Project model ------------------------------------------------------

  getProjectsOverview: () => request<ProjectsOverview>("/v1/projects/overview"),

  getProjectOverview: (projectId: string) => request<ProjectDetail>(`/v1/projects/${projectId}/overview`),

  // Registered server-side before /v1/projects/:projectId, so "map" is never
  // read back as a project id.
  getWorkspaceMap: () => request<WorkspaceMap>("/v1/projects/map"),

  getProjectMap: (projectId: string) => request<ProjectMap>(`/v1/projects/${projectId}/map`),

  // ---- Design systems -----------------------------------------------------

  getProjectDesignSystem: (projectId: string) =>
    request<ProjectDesignSystemView>(`/v1/projects/${projectId}/design-system`),

  // 409 when the project has no repository for the design task to run in.
  generateProjectDesignSystem: (projectId: string, notes?: string) =>
    request<DesignSystemGenerateResult>(`/v1/projects/${projectId}/design-system/generate`, {
      method: "POST",
      body: JSON.stringify({ notes: notes || undefined }),
    }),

  getRepositoryDesignSystem: (repositoryId: string) =>
    request<RepositoryDesignSystemView>(`/v1/repositories/${repositoryId}/design-system`),

  generateRepositoryDesignSystem: (repositoryId: string, notes?: string) =>
    request<DesignSystemGenerateResult>(`/v1/repositories/${repositoryId}/design-system/generate`, {
      method: "POST",
      body: JSON.stringify({ notes: notes || undefined }),
    }),

  // null goes back to the automatic choice.
  setRepositoryDesignBaseProject: (repositoryId: string, projectId: string | null) =>
    request<RepositoryDesignSystemView>(`/v1/repositories/${repositoryId}/design-system/base-project`, {
      method: "PUT",
      body: JSON.stringify({ project_id: projectId }),
    }),

  getDesignSystemVersion: (designSystemId: string) =>
    request<DesignSystemVersion>(`/v1/design-systems/${designSystemId}`),

  // An empty list when the repository follows no design system.
  getRepositoryDesignSystemFiles: (repositoryId: string) =>
    request<{ files: DesignSystemFile[] | null }>(`/v1/repositories/${repositoryId}/design-system/files`),

  getDesignFile: (scope: DesignFileScope, id: string) => request<DesignFileManifest>(`/v1/design-files/${scope}/${id}`),

  // A render can take a few seconds on a large page; it is cached until the file changes.
  fetchDesignFilePreview: async (scope: DesignFileScope, id: string, pageId: number, modified?: number) => {
    const res = await fetchWithTimeout(
      apiUrl(`/v1/design-files/${scope}/${id}/pages/${pageId}/preview?v=${modified ?? 0}`),
      { method: "GET", headers: authHeaders() },
      120_000,
    );
    if (!res.ok) {
      throw await apiErrorFrom(res);
    }
    return res.blob();
  },

  openDesignFile: (scope: DesignFileScope, id: string) =>
    request<void>(`/v1/design-files/${scope}/${id}/open`, { method: "POST" }),

  revealDesignFile: (scope: DesignFileScope, id: string) =>
    request<void>(`/v1/design-files/${scope}/${id}/reveal`, { method: "POST" }),

  getTaskDesign: (repositoryId: string, taskId: string) =>
    request<TaskDesign>(`/v1/repositories/${repositoryId}/tasks/${taskId}/design`),

  getRepositoryModel: (repositoryId: string) => request<RepositoryModel>(`/v1/repositories/${repositoryId}/model`),

  // A scan already running on this repository answers 409, not an error the
  // caller should surface — the running scan is exactly what the add-repository
  // flow wants to poll, so this folds that case back into a normal result.
  startRepositoryScan: async (repositoryId: string): Promise<ProjectScan> => {
    try {
      const res = await request<{ scan: ProjectScan }>(`/v1/repositories/${repositoryId}/scans`, {
        method: "POST",
      });
      return res.scan;
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) {
        const latest = await api.getLatestRepositoryScan(repositoryId);
        if (latest.scan) return latest.scan;
      }
      throw e;
    }
  },

  getLatestRepositoryScan: (repositoryId: string) =>
    request<{ scan: ProjectScan | null }>(`/v1/repositories/${repositoryId}/scans/latest`),

  getScan: (scanId: string) => request<{ scan: ProjectScan }>(`/v1/scans/${scanId}`),

  createComponent: (repositoryId: string, body: NewComponentRequest) =>
    request<Component>(`/v1/repositories/${repositoryId}/components`, {
      method: "POST",
      body: JSON.stringify(body),
    }),

  updateComponent: (componentId: string, patch: ComponentPatch) =>
    request<Component & { gate_ci_tasks?: GateCITask[] }>(`/v1/components/${componentId}`, {
      method: "PATCH",
      body: JSON.stringify(patch),
    }),

  createCheck: (componentId: string, body: Omit<NewCheckRequest, "component_id">) =>
    request<ComponentCheck>(`/v1/components/${componentId}/checks`, {
      method: "POST",
      body: JSON.stringify({ component_id: componentId, ...body }),
    }),

  updateCheck: (checkId: string, patch: CheckPatch) =>
    request<ComponentCheck>(`/v1/checks/${checkId}`, {
      method: "PATCH",
      body: JSON.stringify(patch),
    }),

  deleteCheck: (checkId: string) => request<void>(`/v1/checks/${checkId}`, { method: "DELETE" }),

  updateFinding: (findingId: string, patch: FindingPatch) =>
    request<ComponentFinding>(`/v1/findings/${findingId}`, {
      method: "PATCH",
      body: JSON.stringify(patch),
    }),

  createFindingTask: (repositoryId: string, body: FindingTaskRequest) =>
    request<FindingTaskResult>(`/v1/repositories/${repositoryId}/findings/task`, {
      method: "POST",
      body: JSON.stringify(body),
    }),

  createLink: (body: NewLinkRequest) =>
    request<ComponentLink>("/v1/links", { method: "POST", body: JSON.stringify(body) }),

  updateLink: (linkId: string, patch: LinkPatch) =>
    request<ComponentLink>(`/v1/links/${linkId}`, { method: "PATCH", body: JSON.stringify(patch) }),

  deleteLink: (linkId: string) => request<void>(`/v1/links/${linkId}`, { method: "DELETE" }),

  listWorkspaceResources: () => request<{ resources: WorkspaceResource[] }>("/v1/resources"),

  renameResource: (resourceId: string, name: string) =>
    request<SystemResource>(`/v1/resources/${resourceId}`, { method: "PATCH", body: JSON.stringify({ name }) }),

  // Moves every link of resourceId onto intoResourceId and deletes resourceId;
  // future scans keep resolving its signals to the target.
  mergeResource: (resourceId: string, intoResourceId: string) =>
    request<SystemResource>(`/v1/resources/${resourceId}/merge`, {
      method: "POST",
      body: JSON.stringify({ into_resource_id: intoResourceId }),
    }),

  // Splits linkIds (which must currently point at resourceId) onto a fresh
  // copy of it, confirmed.
  splitResource: (resourceId: string, linkIds: string[]) =>
    request<SystemResource>(`/v1/resources/${resourceId}/split`, {
      method: "POST",
      body: JSON.stringify({ link_ids: linkIds }),
    }),

  // ---- Cloud accounts & environments (Phase 2) ---------------------------

  listCloudAccounts: () => request<{ accounts: CloudAccount[] }>("/v1/cloud-accounts"),

  // The server verifies with the provider before storing; a rejected
  // credential is a 400 {error, code:"cloud_auth"} — see isCloudAuthError.
  createCloudAccount: (data: SaveCloudAccountRequest) =>
    request<CloudAccount>("/v1/cloud-accounts", { method: "POST", body: JSON.stringify(data) }),

  updateCloudAccount: (id: string, data: { label?: string; fields?: Record<string, string> }) =>
    request<CloudAccount>(`/v1/cloud-accounts/${id}`, { method: "PATCH", body: JSON.stringify(data) }),

  verifyCloudAccount: (id: string) => request<CloudAccount>(`/v1/cloud-accounts/${id}/verify`, { method: "POST" }),

  deleteCloudAccount: (id: string) => request<void>(`/v1/cloud-accounts/${id}`, { method: "DELETE" }),

  listCloudResources: (accountId: string, opts: { refresh?: boolean } = {}) =>
    request<{ resources: CloudResource[] }>(
      `/v1/cloud-accounts/${accountId}/resources${opts.refresh ? "?refresh=1" : ""}`,
    ),

  bindEnvironment: (componentId: string, env: DeployEnvironment, body: SaveEnvironmentRequest) =>
    request<ComponentEnvironment>(`/v1/components/${componentId}/environments/${env}`, {
      method: "PUT",
      body: JSON.stringify(body),
    }),

  patchEnvironment: (envId: string, patch: EnvironmentPatch) =>
    request<ComponentEnvironment>(`/v1/environments/${envId}`, {
      method: "PATCH",
      body: JSON.stringify(patch),
    }),

  deleteEnvironment: (envId: string) => request<void>(`/v1/environments/${envId}`, { method: "DELETE" }),

  getEnvironmentOverview: (envId: string) => request<EnvironmentRuntime>(`/v1/environments/${envId}/overview`),

  getEnvironmentLogs: (envId: string, query: RuntimeLogQuery = {}) => {
    const qs = new URLSearchParams();
    if (query.since) qs.set("since", query.since);
    if (query.until) qs.set("until", query.until);
    if (query.min_severity) qs.set("min_severity", query.min_severity);
    if (query.text) qs.set("q", query.text);
    if (query.limit) qs.set("limit", String(query.limit));
    if (query.cursor) qs.set("cursor", query.cursor);
    const suffix = qs.toString();
    return request<RuntimeLogPage>(`/v1/environments/${envId}/logs${suffix ? `?${suffix}` : ""}`);
  },

  getEnvironmentErrors: (envId: string, opts: { since?: string } = {}) =>
    request<{ errors: RuntimeErrorGroup[] }>(
      `/v1/environments/${envId}/errors${opts.since ? `?since=${encodeURIComponent(opts.since)}` : ""}`,
    ),

  getEnvironmentDeployments: (envId: string, opts: { limit?: number } = {}) =>
    request<{ deployments: CloudDeployment[] }>(
      `/v1/environments/${envId}/deployments${opts.limit ? `?limit=${opts.limit}` : ""}`,
    ),

  createErrorTask: (envId: string, group: RuntimeErrorGroup) =>
    request<BoardTask>(`/v1/environments/${envId}/errors/task`, {
      method: "POST",
      body: JSON.stringify(group),
    }),

  createBoundErrorTask: (componentId: string, group: BoundErrorGroup) =>
    request<BoardTask>(`/v1/components/${encodeURIComponent(componentId)}/errors/task`, {
      method: "POST",
      body: JSON.stringify(group),
    }),

  listOpsErrors: (query: OpsErrorsQuery = {}) =>
    request<OpsErrors>(
      `/v1/operations/errors${opsQueryString(
        [
          ["env", query.env],
          ["since", query.since],
          ["include_ignored", query.includeIgnored ? "1" : undefined],
        ],
        query.componentIds,
      )}`,
      {},
      OPS_ERRORS_TIMEOUT_MS,
    ),

  listOpsLogs: (query: OpsLogsQuery = {}) =>
    request<OpsLogs>(
      `/v1/operations/logs${opsQueryString(
        [
          ["env", query.env],
          ["since", query.since],
          ["until", query.until],
          ["min_severity", query.minSeverity],
          ["text", query.text?.trim() || undefined],
          ["limit", query.limit ? String(query.limit) : undefined],
        ],
        query.componentIds,
      )}`,
      {},
      OPS_LOGS_TIMEOUT_MS,
    ),

  getTaskPreviews: (repositoryId: string, taskId: string) =>
    request<{ previews: TaskPreview[] }>(`/v1/repositories/${repositoryId}/tasks/${taskId}/previews`),

  // ---- Observability data sources -------------------------------------

  listDataSourceKinds: () => request<{ kinds: DataSourceKindInfo[] }>("/v1/data-source-kinds"),

  listDataSources: () => request<{ data_sources: DataSource[] }>("/v1/data-sources"),

  getDataSource: (id: string) => request<DataSource>(`/v1/data-sources/${id}`),

  // 201 even when the source cannot be reached: status/status_detail carry
  // the verify that ran after saving. A 400 carries `fields` — see
  // dataSourceFieldErrors.
  createDataSource: (body: SaveDataSourceRequest) =>
    request<DataSource>("/v1/data-sources", { method: "POST", body: JSON.stringify(body) }),

  updateDataSource: (id: string, patch: PatchDataSourceRequest) =>
    request<DataSource>(`/v1/data-sources/${id}`, { method: "PATCH", body: JSON.stringify(patch) }),

  deleteDataSource: (id: string) => request<void>(`/v1/data-sources/${id}`, { method: "DELETE" }),

  verifyDataSource: (id: string) => request<DataSource>(`/v1/data-sources/${id}/verify`, { method: "POST" }),

  discoverDataSource: (id: string, opts: { match?: string; limit?: number } = {}) => {
    const qs = new URLSearchParams();
    if (opts.match) qs.set("match", opts.match);
    if (opts.limit) qs.set("limit", String(opts.limit));
    const suffix = qs.toString();
    return request<DataSourceDiscovery>(
      `/v1/data-sources/${id}/discover${suffix ? `?${suffix}` : ""}`,
      {},
      DATA_SOURCE_UPSTREAM_TIMEOUT_MS,
    );
  },

  // 400 code "bad_query" when the source refused the query, 422 "unsupported"
  // for a kind without metrics, 502 "upstream" when the source failed.
  queryDataSource: (id: string, body: MetricQueryRequest) =>
    request<MetricQueryResult>(`/v1/data-sources/${id}/query`, { method: "POST", body: JSON.stringify(body) }),

  listSignals: () => request<{ signals: ObservabilitySignal[] }>("/v1/signals"),

  listRecipes: () => request<{ recipes: ObservabilityRecipe[] }>("/v1/recipes"),

  // ---- Signal bindings, series and golden metrics ----------------------

  getComponentSignals: (componentId: string, env: DeployEnvironment) =>
    request<ComponentSignals>(`/v1/components/${encodeURIComponent(componentId)}/signals${envQuery(env)}`),

  suggestComponentSignals: (componentId: string, env: DeployEnvironment) =>
    request<ComponentSignals>(
      `/v1/components/${encodeURIComponent(componentId)}/signals/suggest${envQuery(env)}`,
      { method: "POST" },
    ),

  bindComponentSignal: (componentId: string, signal: string, env: DeployEnvironment, body: SaveSignalBindingRequest) =>
    request<SignalBinding>(
      `/v1/components/${encodeURIComponent(componentId)}/signals/${encodeURIComponent(signal)}${envQuery(env)}`,
      { method: "PUT", body: JSON.stringify(body) },
    ),

  confirmSignalBinding: (id: string) =>
    request<SignalBinding>(`/v1/signal-bindings/${encodeURIComponent(id)}/confirm`, { method: "POST" }),

  dismissSignalBinding: (id: string) =>
    request<void>(`/v1/signal-bindings/${encodeURIComponent(id)}/dismiss`, { method: "POST" }),

  deleteSignalBinding: (id: string) => request<void>(`/v1/signal-bindings/${encodeURIComponent(id)}`, { method: "DELETE" }),

  // Errors as queryDataSource: 400 "bad_query" or `fields`, 422 "unsupported", 502 "upstream".
  previewComponentSignal: (componentId: string, body: SignalPreviewRequest) =>
    request<SignalPreview>(
      `/v1/components/${encodeURIComponent(componentId)}/signals/preview`,
      { method: "POST", body: JSON.stringify(body) },
    ),

  getComponentSeries: (componentId: string, query: ComponentSeriesQuery) => {
    const qs = new URLSearchParams({
      env: query.env,
      signals: query.signals.join(","),
      from: new Date(query.from).toISOString(),
      to: new Date(query.to).toISOString(),
    });
    if (query.stepSeconds) qs.set("step_seconds", String(query.stepSeconds));
    if (query.compare) qs.set("compare", "1");
    return request<ComponentSeries>(
      `/v1/components/${encodeURIComponent(componentId)}/series?${qs.toString()}`,
      {},
      OPS_SIGNALS_TIMEOUT_MS,
    );
  },

  getOpsGolden: (query: OpsGoldenQuery) =>
    request<OpsGolden>(
      `/v1/operations/golden${opsQueryString(
        [
          ["env", query.env],
          ["from", new Date(query.from).toISOString()],
          ["to", new Date(query.to).toISOString()],
        ],
        query.componentIds,
      )}`,
      {},
      OPS_SIGNALS_TIMEOUT_MS,
    ),

  // Each table stands alone: one that cannot be read carries `error` (see
  // QueueTableErrorCode) and the call itself still answers 200.
  getComponentQueues: (componentId: string, env: DeployEnvironment) =>
    request<ComponentQueues>(
      `/v1/components/${encodeURIComponent(componentId)}/queues${envQuery(env)}`,
      {},
      OPS_SIGNALS_TIMEOUT_MS,
    ),

  // Each table stands alone, as the queues route's: a failed one carries `error`.
  getComponentEndpoints: (componentId: string, env: DeployEnvironment) =>
    request<ComponentTables>(
      `/v1/components/${encodeURIComponent(componentId)}/endpoints${envQuery(env)}`,
      {},
      OPS_SIGNALS_TIMEOUT_MS,
    ),

  getComponentWeb: (componentId: string, env: DeployEnvironment, table: WebTableName) =>
    request<ComponentTables>(
      `/v1/components/${encodeURIComponent(componentId)}/web${envQuery(env)}&table=${encodeURIComponent(table)}`,
      {},
      OPS_SIGNALS_TIMEOUT_MS,
    ),

  getComponentCrashes: (componentId: string, env: DeployEnvironment) =>
    request<ComponentTables>(
      `/v1/components/${encodeURIComponent(componentId)}/crashes${envQuery(env)}`,
      {},
      OPS_SIGNALS_TIMEOUT_MS,
    ),

  // A binding that cannot be read answers 200 with `error`; 400 `fields`
  // for a bad window, limit or min_duration_ms.
  getComponentTraces: (componentId: string, query: ComponentTracesQuery) => {
    const qs = new URLSearchParams({ env: query.env });
    if (query.since !== undefined) qs.set("since", new Date(query.since).toISOString());
    if (query.until !== undefined) qs.set("until", new Date(query.until).toISOString());
    if (query.minDurationMs) qs.set("min_duration_ms", String(Math.max(0, Math.round(query.minDurationMs))));
    if (query.limit) qs.set("limit", String(query.limit));
    return request<ComponentTraces>(
      `/v1/components/${encodeURIComponent(componentId)}/traces?${qs.toString()}`,
      {},
      OPS_SIGNALS_TIMEOUT_MS,
    );
  },

  // 422 code "unbound" without a confirmed traces.spans binding, 404 for a
  // trace the source does not hold, 502 "upstream", 504 "timeout".
  getComponentTrace: (componentId: string, traceId: string, env: DeployEnvironment) =>
    request<TraceView>(
      `/v1/components/${encodeURIComponent(componentId)}/traces/${encodeURIComponent(traceId)}${envQuery(env)}`,
      {},
      OPS_SIGNALS_TIMEOUT_MS,
    ),

  // Without componentId the id is looked up in every traces source the
  // environment's bindings read; 422 "unbound" when no component has one.
  getOperationsTrace: (traceId: string, opts: { env: DeployEnvironment; componentId?: string }) => {
    const qs = new URLSearchParams({ env: opts.env });
    if (opts.componentId) qs.set("component_id", opts.componentId);
    return request<TraceView>(
      `/v1/operations/traces/${encodeURIComponent(traceId)}?${qs.toString()}`,
      {},
      OPS_SIGNALS_TIMEOUT_MS,
    );
  },

  // ---- Alert rules ---------------------------------------------
  // A refused write answers 400 with `fields` (see dataSourceFieldErrors).

  listAlertRules: (opts: { componentId?: string; env?: DeployEnvironment } = {}) => {
    const qs = new URLSearchParams();
    if (opts.componentId) qs.set("component_id", opts.componentId);
    if (opts.env) qs.set("env", opts.env);
    const suffix = qs.toString();
    return request<{ rules: AlertRule[] | null }>(`/v1/alert-rules${suffix ? `?${suffix}` : ""}`);
  },

  getAlertRule: (id: string) => request<AlertRule>(`/v1/alert-rules/${encodeURIComponent(id)}`),

  createAlertRule: (body: AlertRuleInput) =>
    request<AlertRule>("/v1/alert-rules", { method: "POST", body: JSON.stringify(body) }),

  updateAlertRule: (id: string, body: Partial<AlertRuleInput>) =>
    request<AlertRule>(`/v1/alert-rules/${encodeURIComponent(id)}`, { method: "PATCH", body: JSON.stringify(body) }),

  deleteAlertRule: (id: string) => request<void>(`/v1/alert-rules/${encodeURIComponent(id)}`, { method: "DELETE" }),

  listAlertRuleEvents: (id: string, limit = 50) =>
    request<{ events: AlertRuleEvent[] | null }>(`/v1/alert-rules/${encodeURIComponent(id)}/events?limit=${limit}`),

  backtestAlertRule: (body: AlertBacktestRequest) =>
    request<AlertBacktest>("/v1/alert-rules/backtest", { method: "POST", body: JSON.stringify(body) }, DATA_SOURCE_UPSTREAM_TIMEOUT_MS),

  suggestAlertRules: (componentId: string, environment: DeployEnvironment) =>
    request<{ rules: AlertRuleSuggestion[] | null }>("/v1/alert-rules/suggest", {
      method: "POST",
      body: JSON.stringify({ component_id: componentId, environment }),
    }),

  listNotificationChannels: () => request<{ channels: NotificationChannelInfo[] | null }>("/v1/notification-channels"),

  // ---- Error definitions and AI suggestions ---------------------
  // A refused write answers 400 with `fields` (see dataSourceFieldErrors);
  // the AI routes' 409/503 codes are read by aiJobRefusal.

  listErrorDefinitions: (opts: { repositoryId?: string; componentId?: string; status?: ErrorDefinitionStatus } = {}) => {
    const qs = new URLSearchParams();
    if (opts.repositoryId) qs.set("repository_id", opts.repositoryId);
    if (opts.componentId) qs.set("component_id", opts.componentId);
    if (opts.status) qs.set("status", opts.status);
    const suffix = qs.toString();
    return request<{ definitions: ErrorDefinition[] | null }>(`/v1/error-definitions${suffix ? `?${suffix}` : ""}`);
  },

  createErrorDefinition: (body: ErrorDefinitionInput) =>
    request<ErrorDefinition>("/v1/error-definitions", { method: "POST", body: JSON.stringify(body) }),

  updateErrorDefinition: (id: string, body: ErrorDefinitionInput) =>
    request<ErrorDefinition>(`/v1/error-definitions/${encodeURIComponent(id)}`, { method: "PATCH", body: JSON.stringify(body) }),

  deleteErrorDefinition: (id: string) => request<void>(`/v1/error-definitions/${encodeURIComponent(id)}`, { method: "DELETE" }),

  acceptErrorDefinition: (id: string) =>
    request<ErrorDefinition>(`/v1/error-definitions/${encodeURIComponent(id)}/accept`, { method: "POST" }),

  dismissErrorDefinition: (id: string) =>
    request<ErrorDefinition>(`/v1/error-definitions/${encodeURIComponent(id)}/dismiss`, { method: "POST" }),

  suggestErrorDefinitions: (body: ErrorSuggestRequest) =>
    request<AIJobStarted>("/v1/error-definitions/suggest", { method: "POST", body: JSON.stringify(body) }),

  suggestComponentSignalsAI: (componentId: string, env: DeployEnvironment) =>
    request<AIJobStarted>(`/v1/components/${encodeURIComponent(componentId)}/signals/ai-suggest${envQuery(env)}`, { method: "POST" }),

  getAIJob: (id: string) => request<AIJob>(`/v1/ai-jobs/${encodeURIComponent(id)}`),

  getComponentObservability: (componentId: string, env: DeployEnvironment) =>
    request<ObservabilityReadiness>(`/v1/components/${encodeURIComponent(componentId)}/observability${envQuery(env)}`),

  getComponentConformance: (componentId: string, env: DeployEnvironment) =>
    request<ComponentConformance>(
      `/v1/components/${encodeURIComponent(componentId)}/observability/conformance${envQuery(env)}`,
      {},
      DATA_SOURCE_UPSTREAM_TIMEOUT_MS,
    ),

  bindConformantComponent: (componentId: string, env: DeployEnvironment) =>
    request<ComponentConformance>(
      `/v1/components/${encodeURIComponent(componentId)}/observability/conformance${envQuery(env)}`,
      { method: "POST" },
      DATA_SOURCE_UPSTREAM_TIMEOUT_MS,
    ),

  enableComponentObservability: (componentId: string, body: EnableObservabilityRequest) =>
    request<EnableObservabilityResult>(`/v1/components/${encodeURIComponent(componentId)}/observability/enable`, {
      method: "POST",
      body: JSON.stringify(body),
    }),

  // ---- Releases & delivery --------------------------------------

  getReleaseImpact: (releaseId: string) =>
    request<ReleaseImpact>(`/v1/releases/${encodeURIComponent(releaseId)}/impact`, {}, DATA_SOURCE_UPSTREAM_TIMEOUT_MS),

  listReleases: (repositoryId: string, opts: { componentId?: string; taskId?: string; limit?: number } = {}) => {
    const qs = new URLSearchParams();
    if (opts.componentId) qs.set("component_id", opts.componentId);
    if (opts.taskId) qs.set("task_id", opts.taskId);
    if (opts.limit) qs.set("limit", String(opts.limit));
    const suffix = qs.toString();
    return request<{ releases: Release[] }>(`/v1/repositories/${repositoryId}/releases${suffix ? `?${suffix}` : ""}`);
  },

  listAllReleases: (
    opts: { repositoryId?: string; componentId?: string; statuses?: ReleaseStatus[]; before?: string; limit?: number } = {},
  ) => {
    const qs = new URLSearchParams();
    if (opts.repositoryId) qs.set("repository_id", opts.repositoryId);
    if (opts.componentId) qs.set("component_id", opts.componentId);
    if (opts.statuses?.length) qs.set("status", opts.statuses.join(","));
    if (opts.before) qs.set("before", opts.before);
    if (opts.limit) qs.set("limit", String(opts.limit));
    const suffix = qs.toString();
    return request<{ releases: Release[] }>(`/v1/releases${suffix ? `?${suffix}` : ""}`);
  },

  getRelease: (releaseId: string) => request<Release>(`/v1/releases/${releaseId}`),

  getReleaseCutPreview: (releaseId: string) => request<ReleaseCutPreview>(`/v1/releases/${releaseId}/cut-preview`),

  cutRelease: (releaseId: string, confirm: string, version: string, notes: string) =>
    request<Release>(`/v1/releases/${releaseId}/cut`, {
      method: "POST",
      body: JSON.stringify({ confirm, version, notes }),
    }),

  deployRelease: (releaseId: string, confirm: string) =>
    request<Release>(`/v1/releases/${releaseId}/deploy`, { method: "POST", body: JSON.stringify({ confirm }) }),

  finishRelease: (releaseId: string, confirm: string, note: string) =>
    request<Release>(`/v1/releases/${releaseId}/finish`, {
      method: "POST",
      body: JSON.stringify({ confirm, note }),
    }),

  rollbackRelease: (releaseId: string, confirm: string, note: string) =>
    request<Release>(`/v1/releases/${releaseId}/rollback`, {
      method: "POST",
      body: JSON.stringify({ confirm, note }),
    }),

  dismissRollbackProposal: (releaseId: string) =>
    request<Release | undefined>(`/v1/releases/${encodeURIComponent(releaseId)}/rollback-proposal/dismiss`, { method: "POST" }),

  dismissCutProposal: (releaseId: string) =>
    request<Release>(`/v1/releases/${encodeURIComponent(releaseId)}/cut-proposal/dismiss`, { method: "POST" }),

  // PATCHes the component with only {delivery}: a value sets the override, null clears it.
  updateComponentDelivery: (componentId: string, delivery: ComponentDelivery | null) =>
    request<Component>(`/v1/components/${componentId}`, {
      method: "PATCH",
      body: JSON.stringify({ delivery }),
    }),

  // Nothing persisted — runs the draft checks against production right now.
  testSmokeChecks: (componentId: string, checks: SmokeCheck[]) =>
    request<SmokeTestResponse>(`/v1/components/${componentId}/smoke-checks/test`, {
      method: "POST",
      body: JSON.stringify({ checks }),
    }),

  // 202 either starts a new run or hands back the one already in flight for
  // this component — never two at once.
  generateSmokeChecks: (componentId: string, existing: SmokeCheck[]) =>
    request<SmokeGenerationJob>(`/v1/components/${componentId}/smoke-checks/generate`, {
      method: "POST",
      body: JSON.stringify({ existing }),
    }),

  getSmokeGeneration: (jobId: string) => request<SmokeGenerationJob>(`/v1/smoke-check-generations/${jobId}`),

  cancelSmokeGeneration: (jobId: string) =>
    request<void>(`/v1/smoke-check-generations/${jobId}`, { method: "DELETE" }),

  remoteAccessStatus: () => request<RemoteAccessStatus>("/v1/remote-access"),

  createRemotePairing: (body: RemotePairingRequest) =>
    request<RemotePairing>("/v1/remote-access/pairings", { method: "POST", body: JSON.stringify(body) }),

  cancelRemotePairing: (id: string) =>
    request<void>(`/v1/remote-access/pairings/${encodeURIComponent(id)}`, { method: "DELETE" }),

  listRemoteDevices: () => request<{ devices: RemoteDevice[] }>("/v1/remote-access/devices"),

  revokeRemoteDevice: (id: string) =>
    request<void>(`/v1/remote-access/devices/${encodeURIComponent(id)}`, { method: "DELETE" }),

  remoteAccessAudit: (limit = 100) =>
    request<{ entries: RemoteAuditEntry[] }>(`/v1/remote-access/audit?limit=${limit}`),
};

import { makeApi, Zodios, type ZodiosOptions } from "@zodios/core";
import { z } from "zod";

type ConfigurationMutationState = {
  revision: ConfigurationRevision;
  persistence_status: ConfigurationPersistenceStatus;
  activation_status: ConfigurationActivationStatus;
  changed_fields: Array<string>;
  error_stage?: string | undefined;
  message?: string | undefined;
};
type ConfigurationRevision = string;
type ConfigurationPersistenceStatus = "complete" | "partial" | "none";
type ConfigurationActivationStatus = "active" | "failed" | "not_attempted";
type ConfigurationMutationFailureState = {
  revision?: ConfigurationRevision | undefined;
  persistence_status: ConfigurationPersistenceStatus;
  activation_status: ConfigurationActivationStatus;
  changed_fields: Array<string>;
  error_stage: string;
  message: string;
};
type BrowserSessionList = {
  sessions: Array<BrowserSession>;
  max_sessions: number;
};
type BrowserSession = {
  id: string;
  label: string;
  device_kind: "desktop" | "phone" | "tablet" | "unknown";
  signed_in_at: string;
  last_used_at?: string | undefined;
  expires_at: string;
  current: boolean;
};
type OnboardingCompleteRequest = {
  provider: OnboardingProviderApiKey | OnboardingProviderSignIn;
  admin?:
    | {
        username: string;
        password: string;
      }
    | undefined;
  preferences?: OnboardingPreferences | undefined;
};
type OnboardingProviderApiKey = {
  auth_method: "api_key";
  id: string;
  api_key: string;
  model?: string | undefined;
  reasoning_effort?: string | undefined;
  endpoint?: string | undefined;
  protocol?: ("openai-compatible" | "anthropic") | undefined;
  region?: string | undefined;
};
type OnboardingProviderSignIn = {
  auth_method: "sign_in";
  id: string;
  model?: string | undefined;
  reasoning_effort?: string | undefined;
  endpoint?: string | undefined;
};
type OnboardingPreferences = {
  name: string;
  tone: "direct" | "warm" | "formal";
  detail: "brief" | "thorough";
};
type SignInStartResponse = SignInStartResponseDeviceCode;
type SignInStartResponseDeviceCode = {
  method: "device_code";
  verification_url: string;
  user_code: string;
  device_auth_id: string;
  expires_at: string;
  interval_seconds: number;
};
type ProbeProviderResponse = {
  success: boolean;
  models?: Array<string> | undefined;
  probed_model?: string | undefined;
  error?: string | undefined;
  validation?: ProviderValidation | undefined;
};
type ProviderValidation = {
  outcome: "valid" | "invalid_key" | "no_credit" | "unreachable" | "restricted";
  message?: string | undefined;
};
type Session = {
  id: string;
  type:
    | "chat"
    | "task"
    | "channel"
    | "scheduled"
    | "main"
    | "verifier"
    | "delegate";
  protected?: boolean | undefined;
  needs_attention?: boolean | undefined;
  agent_id: string;
  title: string;
  status: "active" | "archived" | "failed" | "interrupted";
  lifecycle_state?:
    | (
        | "working"
        | "waiting_for_answer"
        | "done"
        | "failed"
        | "stopped"
        | "interrupted"
      )
    | undefined;
  stop_note?:
    | {
        at: string;
        by: string;
        seq: number;
        cause: "stop" | "redirect_pause" | "cascade" | "restart" | "timeout";
        boot_seq?: number | undefined;
      }
    | undefined;
  execution?: ("queued" | "running") | undefined;
  background_command_count?: number | undefined;
  created_at: string;
  updated_at: string;
  model?: string | undefined;
  provider?: string | undefined;
  stats: SessionStats;
  workspace_id?: string | undefined;
  task_id?: string | undefined;
  channel: string;
  partitions: Array<string>;
  last_compaction_summary?: string | undefined;
  agent_ids?: Array<string> | undefined;
  compaction_summaries?: {} | undefined;
  parent_session_id?: string | undefined;
  child_count?: number | undefined;
};
type SessionStats = {
  tokens_in: number;
  tokens_out: number;
  tokens_total: number;
  cost: number;
  tool_calls: number;
  message_count: number;
  tokens_cache_read?: number | undefined;
  tokens_cache_write?: number | undefined;
  by_model?: {} | undefined;
  by_provider?: {} | undefined;
  unpriced_tokens?: number | undefined;
  subscription_tokens?: number | undefined;
};
type ModelTokens = {
  in?: number | undefined;
  out?: number | undefined;
  cache_read?: number | undefined;
  cache_write?: number | undefined;
  cache_hit_ratio?: (number | null) | undefined;
  reasoning?: number | undefined;
  pictures?: number | undefined;
  total: number;
};
type SessionDetail = {
  session: Session;
  history_state: {
    status: "available" | "unavailable";
    reason?:
      | (
          | "index_missing"
          | "index_inconsistent"
          | "catchup_limit"
          | "storage_error"
          | "projection_error"
        )
      | undefined;
    message?: string | undefined;
  };
  messages?: Array<Message> | undefined;
  page_info?:
    | {
        mode: "latest" | "older" | "newer" | "window_refresh";
        limit: number;
        min_rows: number;
        row_count: number;
        source_group_count: number;
        soft_byte_budget: number;
        byte_ceiling: number;
        projected_bytes: number;
        byte_budget_exceeded: boolean;
        stop_reason:
          | "row_target"
          | "source_cap"
          | "clear"
          | "end"
          | "range_end"
          | "byte_budget"
          | "byte_ceiling";
        budget_override?: ("height_floor" | "atomic_group") | undefined;
        first_position?: string | undefined;
        last_position?: string | undefined;
        stopped_at_clear?: boolean | undefined;
        latest_clear?:
          | {
              entry_id: string;
              history_position: string;
            }
          | undefined;
        retention_generation: string;
        context: {
          spans: Array<{
            span_id: string;
            start?: subagent_start | undefined;
            state?: subagent_state | undefined;
            message?: subagent_message | undefined;
            end?: subagent_end | undefined;
            has_run?: boolean | undefined;
          }>;
          duplicate_ids: Array<{
            kind: "message" | "tool";
            id: string;
            canonical_position: string;
            occurrence_count: number;
          }>;
        };
      }
    | undefined;
  has_earlier?: boolean | undefined;
  has_later?: boolean | undefined;
  next_before?: string | undefined;
  next_after?: string | undefined;
  agent_removed?: boolean | undefined;
};
type Message = {
  id: string;
  history_position?: string | undefined;
  client_message_id?: string | undefined;
  input_disposition?:
    | {
        message_id: string;
        client_message_id?: string | undefined;
        state: "discarded";
        reason: "stopped_before_delivery";
      }
    | undefined;
  type?:
    | (
        | "message"
        | "compaction"
        | "system"
        | "tool_call"
        | "turn_canceled"
        | "judge_verdict"
        | "context_window_notice"
        | "provider_fallback"
      )
    | undefined;
  view_membership?: ("chat" | "model" | "both") | undefined;
  role?: ("user" | "assistant" | "system") | undefined;
  content?: string | undefined;
  content_original_size_bytes?: number | undefined;
  summary?: string | undefined;
  timestamp: string;
  tokens?: number | undefined;
  cost?: number | undefined;
  status?: ("ok" | "error" | "interrupted") | undefined;
  attachments?: Array<Attachment> | undefined;
  tool_calls?: Array<ToolCall> | undefined;
  agent_id: string;
  participant?:
    | {
        kind: "human" | "agent";
        display_name: string;
        source?: string | undefined;
        agent?:
          | {
              workspace_id: string;
              agent_id: string;
            }
          | undefined;
      }
    | undefined;
  reply_to_participant?: participant | undefined;
  reply_to_message_id?: string | undefined;
  messages_compacted?: number | undefined;
  truncated?: boolean | undefined;
  truncation_reason?: ("cancelled" | "max_output_tokens") | undefined;
  turn_id?: string | undefined;
  goal_id?: string | undefined;
  canceled_by_user?: string | undefined;
  canceled_by_channel?: string | undefined;
  cancel_method?: ("graceful" | "hard") | undefined;
  descendants_canceled?: Array<string> | undefined;
  model?: string | undefined;
  unavailable_model?: string | undefined;
  unavailable_code?: ("rate_limited" | "model_retired") | undefined;
  provider_says?: string | undefined;
  failure_class?: ("network" | "api") | undefined;
  verdict?: JudgeVerdict | undefined;
  context_window_notice?: ContextWindowNotice | undefined;
  system_subtype?:
    | (
        | "browser_handover_notice"
        | "expiry_notice"
        | "goal_outcome"
        | "helper_event"
        | "subagent_start"
        | "subagent_state"
        | "subagent_message"
        | "subagent_end"
        | "system_line"
      )
    | undefined;
  goal_outcome?: GoalOutcome | undefined;
  system_line?:
    | {
        line_id: string;
        line_type: "info" | "warning" | "error" | "resolved" | "needs_you";
        text: string;
        min_level: "normal" | "verbose";
        created_at: string;
      }
    | undefined;
  helper_event?: HelperEvent | undefined;
  subagent_start?:
    | {
        history_origin?: history_origin | undefined;
        type: "subagent_start";
        session_id: string;
        span_id: string;
        parent_call_id: string;
        task_label: string;
        agent_id?: string | undefined;
        child_session_id?: string | undefined;
        seq?: number | undefined;
      }
    | undefined;
  subagent_state?:
    | {
        history_origin?: history_origin | undefined;
        type: "subagent_state";
        session_id: string;
        child_session_id?: string | undefined;
        span_id: string;
        state:
          | "queued"
          | "running"
          | "needs_input"
          | "stopped"
          | "completed"
          | "failed";
        control_receipt?:
          | {
              seq: number;
              control_id: string;
              verb:
                | "steer"
                | "stop"
                | "stop_all"
                | "redirect"
                | "resume"
                | "respond"
                | "clear_goal";
              state: "queued" | "delivered" | "applied" | "superseded";
              accepted_at: string;
              delivered_at?: string | undefined;
              applied_at?: string | undefined;
              superseded_at?: string | undefined;
              superseded_by_seq?: number | undefined;
              reason?: string | undefined;
              released_control_ids?: Array<string> | undefined;
            }
          | undefined;
        created_at: string;
        seq?: number | undefined;
      }
    | undefined;
  subagent_message?:
    | {
        history_origin?: history_origin | undefined;
        type: "subagent_message";
        session_id: string;
        child_session_id?: string | undefined;
        span_id: string;
        message_id: string;
        kind:
          | "progress"
          | "checkpoint"
          | "artifact"
          | "blocker"
          | "question"
          | "error"
          | "handback"
          | "steer"
          | "respond"
          | "goal_status"
          | "not_delivered";
        text?: string | undefined;
        pct?: number | undefined;
        correlation_id?: string | undefined;
        sender_identity: string;
        untrusted_origin: boolean;
        created_at: string;
        seq?: number | undefined;
      }
    | undefined;
  subagent_end?:
    | {
        history_origin?:
          | {
              position: string;
              entry_id?: string | undefined;
              turn_id?: string | undefined;
              timestamp?: string | undefined;
            }
          | undefined;
        type: "subagent_end";
        session_id: string;
        span_id: string;
        status:
          | "success"
          | "error"
          | "cancelled"
          | "interrupted"
          | "timeout"
          | "parked";
        duration_ms?: number | undefined;
        final_result?: string | undefined;
        reason?:
          | (
              | "parent_timeout"
              | "parent_cancelled"
              | "parent_done_early"
              | "unknown"
            )
          | undefined;
        agent_id?: string | undefined;
        parent_call_id?: string | undefined;
        message?: string | undefined;
        seq?: number | undefined;
      }
    | undefined;
  terminal_outcome?: boolean | undefined;
  room_ref?:
    | {
        room_id: string;
        room_name: string;
        request_id: string;
        role: "request" | "answer";
      }
    | undefined;
  effort?:
    | Partial<{
        chosen: string;
        sent: string;
        reason:
          | "mapped"
          | "not_supported"
          | "continuation"
          | "rejected"
          | "rejected_earlier"
          | "extra_body";
        provider: string;
        model: string;
      }>
    | undefined;
  turn_reasoning_tokens?: number | undefined;
};
type Attachment = {
  type: "image" | "audio" | "video" | "file";
  path: string;
  size: number;
  mime_type: string;
};
type ToolCall = {
  id: string;
  tool: string;
  status:
    | "success"
    | "error"
    | "pending"
    | "denied"
    | "running"
    | "cancelled"
    | "interrupted"
    | "parked";
  duration_ms?: number | undefined;
  error?: string | undefined;
  parameters?: {} | undefined;
  result?: {} | undefined;
  parent_tool_call_id?: string | undefined;
  content_state?: ("full" | "capped" | "emptied") | undefined;
  media?:
    | Array<{
        type: "image" | "audio" | "video" | "file";
        url: string;
        filename: string;
        content_type: string;
        caption?: string | undefined;
        page_number?: number | undefined;
        library_ref?:
          | {
              workspace_id: string;
              path: string;
            }
          | undefined;
      }>
    | undefined;
};
type participant = {
  kind: "human" | "agent";
  display_name: string;
  source?: string | undefined;
  agent?:
    | {
        workspace_id: string;
        agent_id: string;
      }
    | undefined;
};
type JudgeVerdict = {
  id: string;
  scope: "task" | "plan" | "goal";
  task_id?: string | undefined;
  plan_id?: string | undefined;
  round: number;
  met: boolean;
  per_criterion: Array<CriterionVerdict>;
  model: string;
  judged_at: string;
  judge_agent_id: string;
};
type CriterionVerdict = {
  criterion_id: string;
  met: boolean;
  reason: string;
  evidence_quote?: string | undefined;
  evidence_source?:
    | ("diff" | "transcript" | "machine_check" | "file_read" | "session_read")
    | undefined;
  evidence_target?: string | undefined;
  provenance?:
    | (
        | "judge_read"
        | "deterministic_check"
        | "diff"
        | "transcript"
        | "session_read"
        | "none"
      )
    | undefined;
  evidence?:
    | Array<{
        part: string;
        source?: string | undefined;
        target?: string | undefined;
        quote: string;
      }>
    | undefined;
};
type ContextWindowNotice = {
  kind: "provider_retry" | "mid_turn";
  message: string;
};
type GoalOutcome = {
  goal_id: string;
  goal_text: string;
  ending: "met" | "rounds_exhausted" | "stopped_by_user" | "other";
  rounds_used: number;
  max_rounds: number;
  judge_reason?: string | undefined;
  criteria_total?: number | undefined;
  ended_at: string;
};
type HelperEvent = {
  helper_session_id: string;
  helper_title?: string | undefined;
  kind:
    | "verdict_unmet"
    | "not_verified"
    | "stopped"
    | "restarted"
    | "resume_refused"
    | "timed_out"
    | "finished"
    | "question"
    | "blocker"
    | "failed";
  text: string;
  goal_id?: string | undefined;
  created_at: string;
};
type history_origin = {
  position: string;
  entry_id?: string | undefined;
  turn_id?: string | undefined;
  timestamp?: string | undefined;
};
type subagent_start = {
  history_origin?: history_origin | undefined;
  type: "subagent_start";
  session_id: string;
  span_id: string;
  parent_call_id: string;
  task_label: string;
  agent_id?: string | undefined;
  child_session_id?: string | undefined;
  seq?: number | undefined;
};
type subagent_state = {
  history_origin?: history_origin | undefined;
  type: "subagent_state";
  session_id: string;
  child_session_id?: string | undefined;
  span_id: string;
  state:
    | "queued"
    | "running"
    | "needs_input"
    | "stopped"
    | "completed"
    | "failed";
  control_receipt?:
    | {
        seq: number;
        control_id: string;
        verb:
          | "steer"
          | "stop"
          | "stop_all"
          | "redirect"
          | "resume"
          | "respond"
          | "clear_goal";
        state: "queued" | "delivered" | "applied" | "superseded";
        accepted_at: string;
        delivered_at?: string | undefined;
        applied_at?: string | undefined;
        superseded_at?: string | undefined;
        superseded_by_seq?: number | undefined;
        reason?: string | undefined;
        released_control_ids?: Array<string> | undefined;
      }
    | undefined;
  created_at: string;
  seq?: number | undefined;
};
type subagent_message = {
  history_origin?: history_origin | undefined;
  type: "subagent_message";
  session_id: string;
  child_session_id?: string | undefined;
  span_id: string;
  message_id: string;
  kind:
    | "progress"
    | "checkpoint"
    | "artifact"
    | "blocker"
    | "question"
    | "error"
    | "handback"
    | "steer"
    | "respond"
    | "goal_status"
    | "not_delivered";
  text?: string | undefined;
  pct?: number | undefined;
  correlation_id?: string | undefined;
  sender_identity: string;
  untrusted_origin: boolean;
  created_at: string;
  seq?: number | undefined;
};
type subagent_end = {
  history_origin?:
    | {
        position: string;
        entry_id?: string | undefined;
        turn_id?: string | undefined;
        timestamp?: string | undefined;
      }
    | undefined;
  type: "subagent_end";
  session_id: string;
  span_id: string;
  status:
    | "success"
    | "error"
    | "cancelled"
    | "interrupted"
    | "timeout"
    | "parked";
  duration_ms?: number | undefined;
  final_result?: string | undefined;
  reason?:
    | ("parent_timeout" | "parent_cancelled" | "parent_done_early" | "unknown")
    | undefined;
  agent_id?: string | undefined;
  parent_call_id?: string | undefined;
  message?: string | undefined;
  seq?: number | undefined;
};
type SessionHistoryResponse = {
  session_id: string;
  session_tokens_total?: number | undefined;
  entries: Array<Message>;
  has_earlier: boolean;
  has_later: boolean;
  next_before?: string | undefined;
  next_after?: string | undefined;
  page_info: page_info;
};
type page_info = {
  mode: "latest" | "older" | "newer" | "window_refresh";
  limit: number;
  min_rows: number;
  row_count: number;
  source_group_count: number;
  soft_byte_budget: number;
  byte_ceiling: number;
  projected_bytes: number;
  byte_budget_exceeded: boolean;
  stop_reason:
    | "row_target"
    | "source_cap"
    | "clear"
    | "end"
    | "range_end"
    | "byte_budget"
    | "byte_ceiling";
  budget_override?: ("height_floor" | "atomic_group") | undefined;
  first_position?: string | undefined;
  last_position?: string | undefined;
  stopped_at_clear?: boolean | undefined;
  latest_clear?:
    | {
        entry_id: string;
        history_position: string;
      }
    | undefined;
  retention_generation: string;
  context: {
    spans: Array<{
      span_id: string;
      start?: subagent_start | undefined;
      state?: subagent_state | undefined;
      message?: subagent_message | undefined;
      end?: subagent_end | undefined;
      has_run?: boolean | undefined;
    }>;
    duplicate_ids: Array<{
      kind: "message" | "tool";
      id: string;
      canonical_position: string;
      occurrence_count: number;
    }>;
  };
};
type SessionPage = {
  sessions: Array<Session>;
  next_cursor?: string | undefined;
  partial_errors?: Array<string> | undefined;
};
type HostFolderListing = {
  path: string;
  parent?: string | undefined;
  entries: Array<HostFolderEntry>;
};
type HostFolderEntry = {
  name: string;
  path: string;
  mountable: boolean;
  broad?: boolean | undefined;
  reason?: string | undefined;
};
type LibraryEntry = {
  name: string;
  path: string;
  is_dir: boolean;
  is_hidden: boolean;
  size: number;
  modified_at: string;
  mime?: string | undefined;
  mount?: LibraryEntryMount | undefined;
  is_knowledge_base?: boolean | undefined;
  is_text_editable: boolean;
  is_view?: boolean | undefined;
  view?: LibraryEntryView | undefined;
  preview_profile?: ("workspace" | "mail_restricted") | undefined;
  chat_copy?: boolean | undefined;
  preview_scripts_allowed?: boolean | undefined;
};
type LibraryEntryMount = {
  name: string;
  host_path: string;
  broad: boolean;
};
type LibraryEntryView = {
  name: string;
  label: string;
  collection_id: string;
  kind?: string | undefined;
  source?: string | undefined;
};
type LibraryUploadResponse = {
  entries: Array<LibraryEntry>;
};
type KnowledgeGraphResponse = {
  collection_id: string;
  kind: "links" | "backlinks" | "unresolved" | "orphans" | "neighbourhood";
  source_path?: string | undefined;
  nodes: Array<KnowledgeGraphNode>;
  edges: Array<KnowledgeGraphEdge>;
  skipped: Array<KnowledgeGraphSkip>;
  truncated: boolean;
  hop_limit_applied?: number | undefined;
  node_limit_applied?: number | undefined;
};
type KnowledgeGraphNode = {
  path: string;
  title?: string | undefined;
  exists: boolean;
};
type KnowledgeGraphEdge = {
  from_path: string;
  to_path: string;
  link_text?: string | undefined;
  alias?: string | undefined;
  heading?: string | undefined;
  heading_found: boolean;
  block?: string | undefined;
  unresolved_reason?: ("no_match" | "outside_root") | undefined;
  resolution:
    | "exact_path"
    | "unique_basename"
    | "shortest_path"
    | "lexicographic"
    | "unresolved";
  ambiguous: boolean;
  candidates?: Array<string> | undefined;
  embed?: boolean | undefined;
};
type KnowledgeGraphSkip = {
  path: string;
  reason:
    | "symlink"
    | "outside_root"
    | "unreadable"
    | "not_addressable"
    | "node_limit"
    | "hop_limit";
  detail?: string | undefined;
};
type KnowledgeBaseViews = {
  base_path: string;
  is_knowledge_base: boolean;
  collection_id?: string | undefined;
  collection_root?: string | undefined;
  source?: string | undefined;
  views: Array<KnowledgeBaseView>;
  unloadable_count: number;
  unloadable?: Array<KnowledgeBaseUnloadableView> | undefined;
};
type KnowledgeBaseView = {
  name: string;
  label: string;
  kind?: string | undefined;
  unservable?: boolean | undefined;
  unservable_reason?: string | undefined;
  source?: string | undefined;
};
type KnowledgeBaseUnloadableView = {
  name?: string | undefined;
  paths: Array<string>;
  code: string;
  reason: string;
};
type KnowledgeCollectionViews = {
  collection_id: string;
  views: Array<KnowledgeBaseView>;
  unloadable_count: number;
  unloadable?: Array<KnowledgeBaseUnloadableView> | undefined;
};
type KnowledgeOutline = {
  path: string;
  is_knowledge_base: boolean;
  collection_id?: string | undefined;
  headings: Array<KnowledgeOutlineHeading>;
  frontmatter_malformed?: boolean | undefined;
};
type KnowledgeOutlineHeading = {
  level: number;
  text: string;
  slug: string;
  line?: number | undefined;
  byte_offset?: number | undefined;
};
type RecordSchema = {
  types: Array<RecordType>;
  problems: Array<RecordProblem>;
};
type RecordType = {
  schema_version: number;
  type: string;
  label?: string | undefined;
  identity_prefix?: string | undefined;
  properties: Array<PropertyDef>;
  source_path?: string | undefined;
};
type PropertyDef = {
  name: string;
  type:
    | "text"
    | "enum"
    | "relation"
    | "date"
    | "integer"
    | "decimal"
    | "person"
    | "checkbox";
  many: boolean;
  required: boolean;
  label?: string | undefined;
  values?: Array<EnumValueDef> | undefined;
  to?: string | undefined;
  inverse?: string | undefined;
  unit?: string | undefined;
  unit_property?: string | undefined;
  formula?: string | undefined;
};
type EnumValueDef = {
  value: string;
  label?: string | undefined;
  position: number;
  group?: ("open" | "done" | "cancelled") | undefined;
};
type RecordProblem = {
  code:
    | "missing_schema_version"
    | "duplicate_type_declaration"
    | "unknown_property"
    | "unknown_enum_value"
    | "missing_required"
    | "arity_violation"
    | "enum_violation"
    | "type_mismatch"
    | "dangling_relation"
    | "relation_type_mismatch"
    | "cardinality_violation"
    | "duplicate_id"
    | "integer_not_whole"
    | "integer_out_of_range"
    | "candidate_cap_exceeded"
    | "hop_limit_exceeded"
    | "hop_traversal_bound_exceeded"
    | "page_size_clamped"
    | "scope_truncated"
    | "text_search_truncated"
    | "text_search_relaxed"
    | "frontmatter_malformed"
    | "near_unresolved"
    | "aggregate_refused"
    | "index_unavailable"
    | "evaluation_bound_exceeded"
    | "unsupported_operator"
    | "unsupported_parameter"
    | "empty_like_pattern"
    | "empty_in_list"
    | "literal_type_mismatch"
    | "ordering_on_many_property"
    | "comparison_undefined"
    | "date_format_ambiguous"
    | "decimal_scale_exceeded"
    | "stale_record"
    | "orphan_row"
    | "stale_cursor"
    | "unknown_view"
    | "unknown_record_type"
    | "view_part_ineligible"
    | "schema_unreadable"
    | "schema_invalid_yaml"
    | "schema_unsupported_version"
    | "schema_missing_type"
    | "schema_no_properties"
    | "schema_bad_property"
    | "schema_unknown_key"
    | "schema_load_failed";
  reason: string;
  records: Array<string>;
  property?: string | undefined;
  expected?: string | undefined;
  fix?: string | undefined;
  permitted?: Array<string> | undefined;
  paths?: Array<string> | undefined;
};
type VaultRecord = {
  id: string;
  type: string;
  path: string;
  title?: string | undefined;
  version_token?: string | undefined;
  properties: Array<RecordPropertyValue>;
};
type RecordPropertyValue = {
  property: string;
  type?:
    | (
        | "text"
        | "enum"
        | "relation"
        | "date"
        | "integer"
        | "decimal"
        | "person"
        | "checkbox"
      )
    | undefined;
  values: Array<RecordValue>;
};
type RecordValue = {
  type:
    | "text"
    | "enum"
    | "relation"
    | "date"
    | "integer"
    | "decimal"
    | "person"
    | "checkbox";
  text?: string | undefined;
  enum?: string | undefined;
  relation?: RecordRef | undefined;
  date?: string | undefined;
  integer?: string | undefined;
  decimal?: string | undefined;
  person?: RecordRef | undefined;
  checkbox?: boolean | undefined;
};
type RecordRef = {
  link: string;
  resolved: boolean;
  id?: string | undefined;
  type?: string | undefined;
  title?: string | undefined;
};
type RecordQueryRequest = {
  type: string;
  filters?: Array<RecordFilter> | undefined;
  group_by?: Array<string> | undefined;
  sort?: Array<RecordSort> | undefined;
  aggregates?: Array<RecordAggregate> | undefined;
  select?: Array<string> | undefined;
  limit?: number | undefined;
  cursor?: string | undefined;
  hops?: number | undefined;
};
type RecordFilter = {
  property: string;
  op: "eq" | "lt" | "lte" | "gt" | "gte" | "contains" | "is_absent";
  values?: Array<RecordValue> | undefined;
  negate?: boolean | undefined;
  include_absent?: boolean | undefined;
  via?: Array<string> | undefined;
};
type RecordSort = {
  property: string;
  direction: "asc" | "desc";
};
type RecordAggregate = {
  op:
    | "count"
    | "sum"
    | "min"
    | "max"
    | "avg"
    | "median"
    | "stddev"
    | "range"
    | "earliest"
    | "latest"
    | "checked"
    | "unchecked"
    | "empty"
    | "filled"
    | "unique";
  property?: string | undefined;
};
type RecordQueryResponse = {
  records: Array<VaultRecord>;
  complete: boolean;
  problems: Array<RecordProblem>;
  refused: boolean;
  groups?: Array<RecordGroup> | undefined;
  aggregates?: Array<RecordAggregateResult> | undefined;
  limit_applied: number;
  limit_clamped: boolean;
  limit_requested?: number | undefined;
  total_matched?: number | undefined;
  next_cursor?: string | undefined;
};
type RecordGroup = {
  keys: Array<RecordGroupKey>;
  count: number;
  record_ids: Array<string>;
  aggregates?: Array<RecordAggregateResult> | undefined;
};
type RecordGroupKey = {
  property: string;
  absent: boolean;
  value?: RecordValue | undefined;
  label?: string | undefined;
};
type RecordAggregateResult = {
  op:
    | "count"
    | "sum"
    | "min"
    | "max"
    | "avg"
    | "median"
    | "stddev"
    | "range"
    | "earliest"
    | "latest"
    | "checked"
    | "unchecked"
    | "empty"
    | "filled"
    | "unique";
  property?: string | undefined;
  refused: boolean;
  count?: number | undefined;
  value?: RecordValue | undefined;
  excluded_records?: number | undefined;
};
type RecordWriteRequest = RecordWriteRequestCreate | RecordWriteRequestUpdate;
type RecordWriteRequestCreate = {
  mode: "create";
  type: string;
  path: string;
  properties: Array<RecordPropertyValue>;
};
type RecordWriteRequestUpdate = {
  mode: "update";
  type: string;
  id: string;
  version_token: string;
  properties: Array<RecordPropertyValue>;
};
type RelationWriteResponse = {
  record: VaultRecord;
  changed: boolean;
  stored_targets: Array<string>;
  warnings: Array<string>;
};
type ViewPart = {
  part:
    | "table"
    | "list"
    | "tiles"
    | "columns"
    | "calendar"
    | "figures"
    | "chart"
    | "crosstab";
  number?: string | undefined;
  unit?: string | undefined;
  date?: string | undefined;
  image?: string | undefined;
  choice?: string | undefined;
  aggregate?: ViewPartAggregate | undefined;
  grouping?: Array<ViewGroupBy> | undefined;
  subtotals?: {} | undefined;
  properties?: Array<string> | undefined;
};
type ViewPartAggregate = "sum" | "avg" | "min" | "max" | "count";
type ViewGroupBy = {
  property: string;
  direction?: ("asc" | "desc") | undefined;
};
type ViewResult = {
  view: string;
  label: string;
  kind?: string | undefined;
  type?: string | undefined;
  source?: string | undefined;
  property_config?: {} | undefined;
  refusal?: ViewResultRefusal | undefined;
  parts: Array<ViewResultPart>;
  rows: Array<VaultFindRow>;
  rows_truncated?: boolean | undefined;
  complete: boolean;
  complete_reason?: string | undefined;
  aggregates?: Array<VaultFindTotal> | undefined;
  problems: Array<RecordProblem>;
};
type ViewPropertyConfig = Partial<{
  display_name: string;
}>;
type ViewResultRefusal = {
  code: string;
  reason: string;
  remedy: string;
};
type ViewResultPart = {
  part:
    | "table"
    | "list"
    | "tiles"
    | "columns"
    | "calendar"
    | "figures"
    | "chart"
    | "crosstab";
  source: ViewPart;
  columns?: Array<string> | undefined;
  groups?: Array<ViewResultGroup> | undefined;
  totals?: Array<ViewUnitTotal> | undefined;
  excluded_count?: number | undefined;
  excluded_reason?: string | undefined;
  unit_property?: string | undefined;
  excluded_paths?: Array<string> | undefined;
  series?: Array<ViewResultSeries> | undefined;
  crosstab?: ViewResultCrosstab | undefined;
};
type ViewResultGroup = {
  key: string;
  absent?: boolean | undefined;
  count: number;
  paths: Array<string>;
  subtotals: Array<ViewUnitTotal>;
  excluded_count?: number | undefined;
  excluded_reason?: string | undefined;
  excluded_paths?: Array<string> | undefined;
  paths_omitted?: number | undefined;
};
type ViewUnitTotal = {
  property: string;
  op: ViewPartAggregate;
  unit?: string | undefined;
  unit_property?: string | undefined;
  value: string;
  count: number;
};
type ViewResultSeries = {
  unit?: string | undefined;
  points: Array<ViewResultPoint>;
};
type ViewResultPoint = {
  key: string;
  value: string;
  count: number;
};
type ViewResultCrosstab = {
  row_property: string;
  column_property: string;
  row_keys: Array<string>;
  column_keys: Array<string>;
  cells: Array<ViewResultCrosstabCell>;
  excluded_count?: number | undefined;
  excluded_reason?: string | undefined;
  excluded_paths?: Array<string> | undefined;
};
type ViewResultCrosstabCell = {
  row: string;
  column: string;
  unit?: string | undefined;
  value: string;
  count: number;
};
type VaultFindRow = {
  id?: string | undefined;
  path: string;
  title: string;
  collection?: string | undefined;
  line?: number | undefined;
  status?: ("open" | "done") | undefined;
  text?: string | undefined;
  cells: Array<VaultFindCell>;
  joins: Array<VaultFindJoin>;
  stale?: boolean | undefined;
  version_token?: string | undefined;
};
type VaultFindCell = {
  property: string;
  value: string;
  type?:
    | (
        | "text"
        | "enum"
        | "relation"
        | "date"
        | "integer"
        | "decimal"
        | "person"
        | "checkbox"
      )
    | undefined;
  values?: Array<EnumValueDef> | undefined;
  derived?: boolean | undefined;
  relation?: boolean | undefined;
  many?: boolean | undefined;
};
type VaultFindJoin = {
  relation: string;
  target: string;
  cells: Array<VaultFindCell>;
};
type VaultFindTotal = {
  op:
    | "count"
    | "sum"
    | "min"
    | "max"
    | "avg"
    | "median"
    | "stddev"
    | "range"
    | "earliest"
    | "latest"
    | "checked"
    | "unchecked"
    | "empty"
    | "filled"
    | "unique";
  label: string;
  value: string;
  scope: string;
  unit?: string | undefined;
  unit_property?: string | undefined;
  refused?: boolean | undefined;
};
type ViewDef = {
  name: string;
  type?: string | undefined;
  label?: string | undefined;
  filter?: VaultFilterNode | undefined;
  grouping?: Array<ViewGroupBy> | undefined;
  sort?: Array<RecordSort> | undefined;
  properties?: Array<string> | undefined;
  property_config?: {} | undefined;
  layout?:
    | ("table" | "cards" | "board" | "calendar" | "gallery" | "map")
    | undefined;
  kind?:
    | (
        | "table"
        | "list"
        | "tiles"
        | "board"
        | "calendar"
        | "summary"
        | "trend"
        | "breakdown"
      )
    | undefined;
  parts?: Array<ViewPart> | undefined;
  formulas?: {} | undefined;
  aggregates?: Array<RecordAggregate> | undefined;
  limit?: number | undefined;
  disabled?: boolean | undefined;
  source?: string | undefined;
  untranslated?: Array<string> | undefined;
};
type VaultFindRequest = Partial<{
  words: string;
  type: string;
  kind: "note" | "record" | "task" | "attachment";
  filter: VaultFilterNode;
  view: string;
  near: string;
  hops: number;
  join: Array<string>;
  group_by: Array<VaultFindGroupBy>;
  sort: Array<VaultFindSort>;
  select: Array<string>;
  aggregate: Array<VaultFindAggregate>;
  explain: boolean;
  limit: number;
  cursor: string;
  detail: "minimal" | "standard";
  collection: string;
}>;
type VaultFindGroupBy = {
  property: string;
  direction?: ("asc" | "desc" | "ascending" | "descending") | undefined;
};
type VaultFindSort = {
  property: string;
  direction?: ("asc" | "desc" | "ascending" | "descending") | undefined;
};
type VaultFindAggregate = {
  op:
    | "count"
    | "sum"
    | "min"
    | "max"
    | "avg"
    | "median"
    | "stddev"
    | "range"
    | "earliest"
    | "latest"
    | "checked"
    | "unchecked"
    | "empty"
    | "filled"
    | "unique";
  property?: string | undefined;
};
type VaultFilterNode = Partial<{
  all: Array<VaultFilterNode>;
  any: Array<VaultFilterNode>;
  not: VaultFilterNode;
  property: string;
  op:
    | "="
    | "<>"
    | "<"
    | "<="
    | ">"
    | ">="
    | "LIKE"
    | "IN"
    | "IS NULL"
    | "IS NOT NULL";
  value: string | number | boolean | Array<string | number | boolean>;
  values: Array<string>;
}>;
type VaultFindResponse = {
  complete: boolean;
  complete_reason?: string | undefined;
  refused: boolean;
  counts: VaultFindCounts;
  collection?: string | undefined;
  query_echo: string;
  index?: VaultIndexState | undefined;
  rows: Array<VaultFindRow>;
  elided?: number | undefined;
  elided_summary?: string | undefined;
  groups?: Array<VaultFindGroup> | undefined;
  totals: Array<VaultFindTotal>;
  problems: Array<RecordProblem>;
  next: Array<VaultFindAction>;
  nearest_terms?: Array<VaultTermCount> | undefined;
  plan?: Array<VaultFindPlanStep> | undefined;
  next_cursor?: string | undefined;
  limit_applied?: number | undefined;
  limit_clamped?: boolean | undefined;
  limit_requested?: number | undefined;
};
type VaultFindCounts = {
  selected: number;
  evaluated: number;
  shown: number;
};
type VaultIndexState = {
  returned: number;
  agreeing: number;
  epoch?: number | undefined;
};
type VaultFindGroup = {
  property: string;
  key: string;
  absent?: boolean | undefined;
  count: number;
  paths: Array<string>;
  subgroups?: Array<VaultFindSubgroup> | undefined;
};
type VaultFindSubgroup = {
  property: string;
  key: string;
  absent?: boolean | undefined;
  count: number;
  paths: Array<string>;
};
type VaultFindAction = {
  label: string;
  call: string;
};
type VaultTermCount = {
  term: string;
  documents: number;
};
type VaultFindPlanStep = {
  stage:
    | "scope"
    | "narrow"
    | "retrieve"
    | "compare"
    | "join"
    | "group"
    | "sort"
    | "aggregate"
    | "render";
  property?: string | undefined;
  source?:
    | ("properties_index" | "text_index" | "go_comparator" | "schema" | "none")
    | undefined;
  detail: string;
};
type FileSearchResponse = {
  hits: Array<FileSearchHit>;
  truncated: boolean;
  truncated_reason?:
    | (
        | "max_files"
        | "max_bytes"
        | "max_matches"
        | "max_depth"
        | "deadline"
        | "canceled"
        | "max_output"
        | "root_lost"
      )
    | undefined;
  truncated_root?: string | undefined;
  limits_applied: {
    files: number;
    bytes: number;
    matches: number;
    matches_per_file: number;
    depth: number;
    deadline_ms: number;
    output_bytes: number;
  };
  stats: {
    files_visited: number;
    bytes_scanned: number;
    files_skipped_problems: number;
    files_pruned_ignored: number;
    files_skipped_per_file_cap: number;
    hits_capped_per_file: number;
    dirs_visited?: number | undefined;
    files_filtered_glob?: number | undefined;
    files_skipped_binary?: number | undefined;
    ignore_files_unreadable?: number | undefined;
    files_skipped_long_line?: number | undefined;
    files_filtered_type?: number | undefined;
    files_filtered_metadata?: number | undefined;
    files_without_created_date?: number | undefined;
  };
};
type FileSearchHit = {
  path: string;
  match_kind: "name" | "content";
  match_count?: number | undefined;
  is_dir?: boolean | undefined;
  line?: number | undefined;
  excerpt?: string | undefined;
  context_before?: Array<string> | undefined;
  context_after?: Array<string> | undefined;
  size_bytes?: number | undefined;
  modified_at?: string | undefined;
  created_at?: string | undefined;
};
type VaultSearchResponse = {
  collection_id: string;
  complete: boolean;
  complete_reason?: string | undefined;
  notes: Array<VaultSearchNoteHit>;
  records: Array<VaultSearchRecordHit>;
  views: Array<VaultSearchViewHit>;
  attachments?: Array<VaultSearchAttachmentHit> | undefined;
  notes_searched?: number | undefined;
  notes_total_known?: number | undefined;
  notes_capped_at_limit?: boolean | undefined;
  statement?: string | undefined;
  limit_clamped?: boolean | undefined;
  limit_requested?: number | undefined;
};
type VaultSearchNoteHit = {
  path: string;
  title: string;
  snippet?: string | undefined;
  excerpt_unavailable?: boolean | undefined;
};
type VaultSearchRecordHit = {
  path: string;
  title: string;
  id?: string | undefined;
  record_type?: string | undefined;
  cells: Array<VaultFindCell>;
};
type VaultSearchViewHit = {
  view: string;
  label: string;
  kind?: string | undefined;
  type?: string | undefined;
};
type VaultSearchAttachmentHit = {
  path: string;
  name: string;
};
type ValidationReport = {
  complete: boolean;
  problems: Array<RecordProblem>;
  records_checked: number;
  types_checked: number;
  types?: Array<string> | undefined;
};
type Agent = {
  programs?: Array<string> | undefined;
  revision: ConfigurationRevision;
  persistence_status?: ConfigurationPersistenceStatus | undefined;
  activation_status?: ConfigurationActivationStatus | undefined;
  changed_fields?: Array<string> | undefined;
  error_stage?: string | undefined;
  message?: string | undefined;
  editable_fields?: Array<AgentFieldDescriptor> | undefined;
  id: string;
  name: string;
  type: "core" | "system" | "Main" | "Subagent" | "subagent_3p";
  locked: boolean;
  figure: AgentFigure;
  role: AgentRole;
  color?: AgentColor | undefined;
  model?: string | undefined;
  provider?: string | undefined;
  reasoning_effort?: string | undefined;
  description?: string | undefined;
  status: "active" | "idle" | "draft" | "error";
  soul: string;
  warning?: string | undefined;
  max_tool_iterations: number;
  max_tool_iterations_source: MaxToolIterationsSource;
  max_tool_iterations_override?: number | undefined;
  max_tool_iterations_override_ignored: boolean;
  tools_cfg?: AgentToolsCfg | undefined;
  fallback_models?: Array<FallbackModel> | undefined;
  model_params?: AgentModelParams | undefined;
  stats?: AgentStats | undefined;
  skill_grants?: {} | undefined;
  skills?: Array<string> | undefined;
  stale_skill_grants?: Array<string> | undefined;
  updated_at?: string | undefined;
  voice?: (string | null) | undefined;
  executor?: ExecutorConfig | undefined;
  degraded_reason?: "needs_provider" | undefined;
  needs_model: boolean;
  context_window_effective?: number | undefined;
  full_skills_tokens?: number | undefined;
  context_window_source?: ContextWindowSource | undefined;
  context_window_clamped?: boolean | undefined;
  context_window_override?: number | undefined;
  memory_enabled?: boolean | undefined;
};
type AgentFieldDescriptor = {
  name: string;
  editable: boolean;
  reason?: string | undefined;
};
type AgentFigure = "Robot" | "Man" | "Woman" | "Omnipus" | "Monogram";
type AgentRole =
  | "writer"
  | "designer"
  | "image"
  | "video"
  | "audio"
  | "social"
  | "developer"
  | "data"
  | "analyst"
  | "itops"
  | "automation"
  | "security"
  | "quality"
  | "science"
  | "orchestrator"
  | "project"
  | "product"
  | "sales"
  | "marketing"
  | "finance"
  | "legal"
  | "support"
  | "documents"
  | "researcher"
  | "people"
  | "tutor"
  | "knowledge"
  | "translator"
  | "general"
  | "personal"
  | "office";
type AgentColor =
  | "#6E8BA8"
  | "#7A8C9E"
  | "#4F8A80"
  | "#5E6973"
  | "#7B7290"
  | "#B76E79"
  | "#A97142"
  | "#9C8A5B"
  | "#CDBA96"
  | "#8E9196";
type MaxToolIterationsSource = "global" | "agent";
type AgentToolsCfg = Partial<{
  builtin: {
    policies: {};
  };
  mcp: Partial<{
    servers: Array<AgentToolsMcpServerBinding>;
  }>;
  skills: AgentSkillsCfg;
}>;
type AgentToolsMcpServerBinding = {
  id: string;
  tools?: Array<string> | undefined;
};
type AgentSkillsCfg = {
  policies: {};
};
type ToolPolicy = "allow" | "ask" | "deny";
type FallbackModel = {
  model: string;
  provider?: string | undefined;
  reasoning_effort?: string | undefined;
};
type AgentModelParams = Partial<{
  temperature: number;
  max_tokens: number;
}>;
type AgentStats = {
  total_sessions: number;
  total_tokens: number;
  total_cost: number;
  last_active?: string | undefined;
};
type ExecutorConfig = Partial<{
  kind: "native" | "external-cli" | "remote-a2a";
  cli: ExternalCliTool;
  effective_cli_path: string;
  effective_preset_args: string;
  program_warning: string;
  env_overrides: {};
  cli_args: string;
}>;
type ExternalCliTool = "claude-code" | "codex" | "opencode";
type ContextWindowSource = "operator" | "live" | "catalog" | "floor";
type AgentToolsUpdateRequest = {
  revision: ConfigurationRevision;
  override_names: Array<string>;
  config?: AgentToolsCfg | undefined;
  builtin?:
    | {
        policies: {};
        mode?: ("explicit" | "inherit") | undefined;
        visible?: Array<string> | undefined;
      }
    | undefined;
  mcp?:
    | Partial<{
        servers: Array<AgentToolsMcpServerBinding>;
      }>
    | undefined;
  skills?: AgentSkillsCfg | undefined;
};
type AgentCreateRequest =
  | AgentCreateRequestMain
  | AgentCreateRequestSubagent
  | AgentCreateRequestSubagent3p;
type AgentCreateRequestMain = {
  mcp_servers?: Array<AgentMCPBinding> | undefined;
  tool_policy_changes?: ToolPolicyChanges | undefined;
  type: "Main";
  name: string;
  description?: string | undefined;
  model?: string | undefined;
  provider?: string | undefined;
  reasoning_effort?: string | undefined;
  figure?: AgentFigure | undefined;
  role?: AgentRole | undefined;
  color?: AgentColor | undefined;
  tools_cfg?: AgentToolsCfg | undefined;
  fallback_models?: Array<FallbackModel> | undefined;
  model_params?:
    | Partial<{
        temperature: number;
        max_tokens: number;
      }>
    | undefined;
  skills?: Array<string> | undefined;
  soul: string;
  voice?: (string | null) | undefined;
  max_tool_iterations?: number | undefined;
};
type AgentMCPBinding = {
  id: string;
  tools?: Array<string> | undefined;
};
type ToolPolicyChanges = Partial<{
  set: {};
  remove: Array<string>;
}>;
type AgentCreateRequestSubagent = {
  mcp_servers?: Array<AgentMCPBinding> | undefined;
  tool_policy_changes?: ToolPolicyChanges | undefined;
  type: "Subagent";
  name: string;
  description?: string | undefined;
  model?: string | undefined;
  provider?: string | undefined;
  reasoning_effort?: string | undefined;
  figure?: AgentFigure | undefined;
  role?: AgentRole | undefined;
  color?: AgentColor | undefined;
  tools_cfg?: AgentToolsCfg | undefined;
  fallback_models?: Array<FallbackModel> | undefined;
  model_params?:
    | Partial<{
        temperature: number;
        max_tokens: number;
      }>
    | undefined;
  skills?: Array<string> | undefined;
  soul: string;
  max_tool_iterations?: number | undefined;
};
type AgentCreateRequestSubagent3p = {
  type: "subagent_3p";
  name: string;
  description?: string | undefined;
  model?: string | undefined;
  provider?: string | undefined;
  figure?: AgentFigure | undefined;
  role?: AgentRole | undefined;
  color?: AgentColor | undefined;
  executor: ExecutorConfigCreate;
  max_tool_iterations?: number | undefined;
};
type ExecutorConfigCreate = {
  cli: ExternalCliTool;
  env_overrides?: {} | undefined;
  cli_args?: string | undefined;
};
type AgentUpdateRequest = {
  programs?: Array<string> | undefined;
  revision: ConfigurationRevision;
  mcp_servers?: Array<AgentMCPBinding> | undefined;
  tool_policy_changes?: ToolPolicyChanges | undefined;
  name?: string | undefined;
  description?: string | undefined;
  model?: string | undefined;
  provider?: string | undefined;
  reasoning_effort?: string | undefined;
  context_window_override?: (number | null) | undefined;
  soul?: string | undefined;
  max_tool_iterations?: (number | null) | undefined;
  figure?: AgentFigure | undefined;
  role?: AgentRole | undefined;
  color?: AgentColor | undefined;
  fallback_models?: Array<FallbackModelPair> | undefined;
  model_params?:
    | Partial<{
        temperature: number;
        max_tokens: number;
      }>
    | undefined;
  tools_cfg?: AgentToolsCfg | undefined;
  skills?: Array<string> | undefined;
  voice?: (string | null) | undefined;
  executor?: ExecutorConfigUpdate | undefined;
  memory_enabled?: boolean | undefined;
};
type FallbackModelPair = {
  model: string;
  provider: string;
  reasoning_effort?: string | undefined;
};
type ExecutorConfigUpdate = Partial<{
  env_overrides: {};
  env_overrides_remove: Array<string>;
  cli_args: string;
}>;
type AgentDetail = {
  programs?: Array<string> | undefined;
  id: string;
  name?: string | undefined;
  description?: string | undefined;
  type?: ("core" | "system" | "Main" | "Subagent" | "subagent_3p") | undefined;
  locked?: boolean | undefined;
  model?: string | undefined;
  provider?: string | undefined;
  reasoning_effort?: (string | null) | undefined;
  fallback_models?: Array<FallbackModel> | undefined;
  model_params?: AgentModelParams | undefined;
  max_tool_iterations?: (number | null) | undefined;
  context_window_override?: (number | null) | undefined;
  memory_enabled?: boolean | undefined;
  voice?: (string | null) | undefined;
  figure?: AgentFigure | undefined;
  role?: AgentRole | undefined;
  color?: AgentColor | undefined;
  skills?: Array<string> | undefined;
  stale_skill_grants?: Array<string> | undefined;
  tool_permissions?: Array<AgentToolPermission> | undefined;
  skill_permissions?: Array<AgentSkillPermission> | undefined;
  stored_overrides?: {} | undefined;
  connectors?: Array<AgentMCPBinding> | undefined;
  soul?: string | undefined;
  agent_md?: string | undefined;
  revision: ConfigurationRevision;
  activation_status?: ConfigurationActivationStatus | undefined;
  editable_fields?: Array<AgentFieldDescriptor> | undefined;
  executor?: ExecutorConfig | undefined;
  runnable?: boolean | undefined;
  program_warning?: string | undefined;
  has_main_chat?: boolean | undefined;
  truncated_fields?: Array<string> | undefined;
  absent_fields?: Array<string> | undefined;
  model_chain?: Array<AgentModelChainEntry> | undefined;
  legacy_fallbacks?: Array<string> | undefined;
  skill_grants?: {} | undefined;
  stored_skill_overrides?: {} | undefined;
  subagents?:
    | {
        allow_agents: Array<string>;
        model?:
          | {
              primary: string;
              provider: string;
              fallbacks: Array<string>;
            }
          | undefined;
      }
    | undefined;
  created_at?: (string | null) | undefined;
  updated_at?: (string | null) | undefined;
};
type AgentToolPermission = {
  tool: string;
  effective: "allow" | "ask" | "deny";
  override: "allow" | "ask" | "deny" | null;
  description?: string | undefined;
};
type AgentSkillPermission = {
  skill: string;
  effective: "allow" | "ask" | "deny";
  override: "allow" | "ask" | "deny" | null;
};
type AgentModelChainEntry = {
  position: string;
  model: string;
  provider: string | null;
  provider_configured: boolean;
  model_offered: boolean | null;
  accepts_images: boolean | null;
  effort_options: Array<string> | null;
  warning?: string | undefined;
};
type AgentPreview = {
  preview_of: "Main" | "Subagent" | "subagent_3p";
  tool_permissions?: Array<AgentToolPermission> | undefined;
  connectors?: Array<AgentMCPBinding> | undefined;
  absent_fields?: Array<string> | undefined;
  truncated_fields?: Array<string> | undefined;
};
type ExecutorDefaults = {
  cli: ExternalCliTool;
  auto_applied_flags: Array<string>;
  notes: string;
};
type ExecutorCommandPreviewRequest = {
  cli: ExternalCliTool;
  model?: string | undefined;
  cli_args?: string | undefined;
  max_tool_iterations?: number | undefined;
};
type ExecutorSmokeTestRequest = {
  cli: ExternalCliTool;
  agent_id?: string | undefined;
  model?: string | undefined;
  cli_args?: string | undefined;
};
type ToolRegistryEntry = {
  name: string;
  description: string;
  scope: "core" | "general";
  category: string;
  source: "builtin" | "mcp";
  server_id?: string | undefined;
  auto_approve?: ("runs" | "runs_if_args" | "asks") | undefined;
  visibility: ModelVisibility;
  visibility_locked: boolean;
  permission_fixed: boolean;
};
type ModelVisibility = "hidden" | "name_only" | "name_and_description" | "full";
type PermissionSettings = {
  policies: {};
  skill_policies: {};
  visibility: {};
  skill_visibility: {};
  skill_trust: ToolPolicy;
};
type PermissionSettingsPatch = Partial<{
  policies: {};
  skill_policies: {};
  visibility: {};
  skill_visibility: {};
  skill_trust: ToolPolicy;
}>;
type AgentSkillEntry = {
  key: string;
  name: string;
  display_name: string;
  granted: boolean;
  project_workspace: string | null;
  configured_policy: "allow" | "ask" | "deny" | null;
  global_policy: ToolPolicy;
  effective_policy: ToolPolicy;
  unverified: boolean;
};
type SkillInstallReview = {
  review_id: string;
  name: string;
  version: string;
  revision: ConfigurationRevision;
  verification: "matched" | "no_registry_hash" | "mismatch" | "unavailable";
  verified: boolean;
  suggested_category:
    | "tools"
    | "business"
    | "development"
    | "testing_security"
    | "data_ai"
    | "devops"
    | "documentation"
    | "content_media"
    | "research"
    | "lifestyle"
    | "databases"
    | "blockchain"
    | "uncategorised"
    | null;
  replaces_existing: boolean;
  has_local_changes_to_replace: boolean;
  expires_at: string;
};
type SkillInstallReviewStatus = {
  review_id: string;
  state:
    | "staged"
    | "publishing"
    | "installed"
    | "failed"
    | "expired"
    | "cancelled";
  revision: ConfigurationRevision;
  installed_revision: string | null;
  replaced_revision: string | null;
  reason?: string | undefined;
};
type SkillTrustApprovalRequest = {
  revision: ConfigurationRevision;
};
type SkillTrustApproval = {
  key: string;
  revision: ConfigurationRevision;
  approved_by: string;
  approved_at: string;
};
type SkillCategoryUpdateRequest = {
  category: SkillCategory;
};
type SkillCategory =
  | "tools"
  | "business"
  | "development"
  | "testing_security"
  | "data_ai"
  | "devops"
  | "documentation"
  | "content_media"
  | "research"
  | "lifestyle"
  | "databases"
  | "blockchain"
  | "uncategorised";
type ChannelEntry = {
  id: ChannelId;
  instance_id?: string | undefined;
  name: string;
  transport:
    | "websocket"
    | "webhook"
    | "bridge"
    | "native"
    | "tcp"
    | "http"
    | "serial"
    | "email";
  enabled: boolean;
  description: string;
  identity?: ChannelIdentity | undefined;
  native_available?: boolean | undefined;
  degraded?: boolean | undefined;
  degraded_reason?: string | undefined;
  last_dropped_at?: string | undefined;
  outbound_policy?: ("reply_only" | "agent_may_start") | undefined;
  rejected_senders?: ChannelRejectedSenders | undefined;
};
type ChannelId = string;
type ChannelIdentity = {
  kind: "agent" | "user";
  id?: string | undefined;
};
type ChannelRejectedSenders = {
  count: number;
  recent: Array<string>;
};
type ConfigView = Partial<
  {
    gateway: ConfigViewGateway;
  } & {
    [key: string]: any;
  }
>;
type ConfigViewGateway = Partial<
  {
    log_level: string;
    log_level_env_override: boolean;
  } & {
    [key: string]: any;
  }
>;
type AuditLogResponse = {
  entries: Array<AuditEntry>;
  chain_status: "valid" | "broken" | "unknown";
  chain_broken_index?: number | undefined;
};
type AuditEntry = {
  timestamp: string;
  event: string;
  decision?: ("allow" | "deny" | "error") | undefined;
  agent_id?: string | undefined;
  session_id?: string | undefined;
  user?: string | undefined;
  tool?: string | undefined;
  command?: string | undefined;
  parameters?: {} | undefined;
  policy_rule?: string | undefined;
  details?: {} | undefined;
  fields?: {} | undefined;
  actor?: string | undefined;
  resource?: string | undefined;
  old_value?: unknown | undefined;
  new_value?: unknown | undefined;
};
type PerformanceSettings = Partial<{
  max_parallel_agents: number;
  effective_max_parallel_agents: number;
  max_parallel_agents_configured: boolean;
  goal_max_rounds: number;
  goal_reminder_quiet_seconds: number;
  goal_stalled_checkin_enabled: boolean;
  goal_stalled_checkin_minutes: number;
  max_tool_iterations: number;
  max_tool_iterations_saved_state: MaxToolIterationsSavedState;
  max_tool_iterations_saved_raw: number;
  max_tool_iterations_lowered_agents: Array<MaxToolIterationAgentChange>;
  pending_apply: PerformancePendingApply;
}>;
type MaxToolIterationsSavedState = "ok" | "missing" | "below_min" | "above_max";
type MaxToolIterationAgentChange = {
  agent_id: string;
  agent_name: string;
  old_value: number;
  new_value: number;
};
type PerformancePendingApply = {
  stage: "refresh" | "reload";
  changed_fields: Array<
    | "max_parallel_agents"
    | "goal_max_rounds"
    | "goal_reminder_quiet_seconds"
    | "goal_stalled_checkin_enabled"
    | "goal_stalled_checkin_minutes"
    | "max_tool_iterations"
  >;
};
type PerformanceSettingsUpdate = Partial<{
  max_parallel_agents: number;
  goal_max_rounds: number;
  goal_reminder_quiet_seconds: number;
  goal_stalled_checkin_enabled: boolean;
  goal_stalled_checkin_minutes: number;
  max_tool_iterations: number;
  confirmed_lowering: Array<MaxToolIterationsConfirmedAgent>;
}>;
type MaxToolIterationsConfirmedAgent = {
  agent_id: string;
  old_value: number;
};
type MaxToolIterationsLoweringPreview = {
  value: number;
  agents: Array<MaxToolIterationAgentChange>;
};
type MaxToolIterationsLoweringConflict = {
  error: string;
  code: string;
  preview: MaxToolIterationsLoweringPreview;
};
type PerformanceReloadFailedDetails = {
  stage: "refresh" | "reload";
  changed_fields: Array<
    | "max_parallel_agents"
    | "goal_max_rounds"
    | "goal_reminder_quiet_seconds"
    | "goal_stalled_checkin_enabled"
    | "goal_stalled_checkin_minutes"
    | "max_tool_iterations"
  >;
  lowered_agents: Array<MaxToolIterationAgentChange>;
};
type PerformanceReloadFailedError = {
  error: string;
  code: string;
  details: PerformanceReloadFailedDetails;
};
type Provider = {
  id: string;
  name: string;
  display_name?: string | undefined;
  status:
    | "connected"
    | "disconnected"
    | "error"
    | "unknown-provider"
    | "signed_in"
    | "expired";
  protocol?:
    | ("openai-compatible" | "anthropic" | "google" | "ollama" | "bedrock")
    | undefined;
  custom?: boolean | undefined;
  company?: string | undefined;
  region?: string | undefined;
  locality?: ("local" | "cloud") | undefined;
  auth_method: "api_key" | "sign_in";
  account_label?: string | undefined;
  dependents: Array<ProviderDependent>;
  backs_default: boolean;
  updated_at?: string | undefined;
  models: Array<string>;
  has_models_endpoint?: boolean | undefined;
  has_api_key?: boolean | undefined;
  warning?: string | undefined;
  error?: string | undefined;
  validation?: ProviderValidation | undefined;
};
type ProviderDependent = {
  id: string;
  name: string;
  role: "primary" | "fallback" | "passthrough" | "recap" | "image" | "voice";
};
type ProviderDeleteRequest = Partial<{
  new_default: DefaultModelUpdateRequest;
}>;
type DefaultModelUpdateRequest = {
  provider: string;
  model: string;
  reasoning_effort?: string | undefined;
};
type ProviderDeleteResponse = {
  deleted: boolean;
  dependents: Array<ProviderDependent>;
  default_changed: boolean;
  new_default?: DefaultModelUpdateRequest | undefined;
};
type DefaultModel = {
  provider: string;
  model: string;
  reasoning_effort?: string | undefined;
  context_window?: number | undefined;
  window_source?: ContextWindowSource | undefined;
  window_unknown?: boolean | undefined;
};
type EntitlementResponse = {
  models: Array<EntitlementModel>;
  checked_at: string;
  cached: boolean;
};
type EntitlementModel = {
  id: string;
  entitled: boolean;
  limits: "known" | "unknown";
};
type ProvidersCatalog = {
  schema_version: "2.0.0";
  version: string;
  updated_at: string;
  source: string;
  default_resize_limits: CatalogResizeLimits;
  providers: Array<CatalogProvider>;
  served_from: "embedded" | "pulled";
  stale: boolean;
};
type CatalogResizeLimits = {
  long_edge_px: number;
  max_bytes: number;
  max_patches?: number | undefined;
};
type CatalogProvider = {
  id: string;
  name: string;
  company: string;
  api: string;
  protocol?:
    | ("openai-compatible" | "anthropic" | "google" | "ollama" | "bedrock")
    | undefined;
  protocols?: Array<CatalogProtocol> | undefined;
  env?: Array<string> | undefined;
  region?: string | undefined;
  regions?: Array<CatalogProviderRegion> | undefined;
  plan?: string | undefined;
  tier: "popular" | "standard" | "unsupported";
  unsupported_reason?:
    | ("cloud-iam" | "deployment-url" | "withdrawn")
    | undefined;
  auth_methods: Array<"api_key" | "sign_in">;
  aliases: Array<string>;
  locality: "local" | "cloud";
  resize_limits?: CatalogResizeLimits | undefined;
  models: Array<CatalogModel>;
};
type CatalogProtocol = {
  protocol: "openai-compatible" | "anthropic" | "google" | "ollama" | "bedrock";
  api: string;
};
type CatalogProviderRegion = {
  id: string;
  group: "" | "us" | "eu" | "apac" | "jp" | "au" | "global";
};
type CatalogModel = {
  id: string;
  name: string;
  release_date?: string | undefined;
  context_window: number;
  max_output_tokens: number;
  input_modalities: Array<"text" | "image" | "pdf" | "audio" | "video">;
  tool_call: boolean;
  status: "active" | "retired";
  disputed?: boolean | undefined;
  inference_profiles?:
    | Array<"us" | "eu" | "apac" | "jp" | "au" | "global">
    | undefined;
  window_source?: ContextWindowSource | undefined;
  window_unknown?: boolean | undefined;
  reasoning?: CatalogModelReasoning | undefined;
};
type CatalogModelReasoning = {
  levels: Array<string>;
  switch: boolean;
};
type ContextSettings = {
  mcp_result_cap: number;
  builtin_success_cap: number;
  builtin_failure_cap: number;
  tool_result_share_fraction: number;
  ingest_bound_bytes: number;
  default_context_window?: (number | null) | undefined;
  model_overrides: Array<ContextModelOverride>;
};
type ContextModelOverride = {
  provider: string;
  model: string;
  context_window: number;
};
type ContextSettingsUpdate = Partial<{
  mcp_result_cap: number;
  builtin_success_cap: number;
  builtin_failure_cap: number;
  tool_result_share_fraction: number;
  ingest_bound_bytes: number;
  default_context_window: number | null;
  model_overrides: Array<ContextModelOverride>;
}>;
type IntegrationProvidersResponse = {
  search: Array<IntegrationProvider>;
  voice: Array<IntegrationProvider>;
  active_search?: string | undefined;
  active_voice?: string | undefined;
  default_search?: string | undefined;
  fallback_search?: (string | null) | undefined;
  fallback_ignored_reason?: string | undefined;
  native_search_in_effect?: boolean | undefined;
};
type IntegrationProvider = {
  id:
    | "brave"
    | "tavily"
    | "perplexity"
    | "duckduckgo"
    | "glm"
    | "baidu"
    | "exa"
    | "elevenlabs"
    | "groq"
    | "audio-model";
  kind: "search" | "voice";
  display_name: string;
  configured: boolean;
  requires_key: boolean;
  search_depth_cap?: string | undefined;
  active?: boolean | undefined;
  usable?: boolean | undefined;
  fallback?: boolean | undefined;
  fallback_automatic?: boolean | undefined;
};
type Skill = {
  has_local_changes: boolean;
  revision: ConfigurationRevision;
  category: SkillCategory;
  trust_approved: boolean;
  load_error?: string | undefined;
  persistence_status?: ConfigurationPersistenceStatus | undefined;
  activation_status?: ConfigurationActivationStatus | undefined;
  changed_fields?: Array<string> | undefined;
  error_stage?: string | undefined;
  message?: string | undefined;
  id: string;
  name: string;
  version: string;
  description?: string | undefined;
  author?: string | undefined;
  source?: ("builtin" | "global" | "workspace") | undefined;
  full_tokens?: number | undefined;
  verified: boolean;
  status: "active" | "disabled" | "inactive" | "error";
  agent_assignment?: string | undefined;
  argument_hint?: string | undefined;
  last_invoked?: (string | null) | undefined;
};
type Task = {
  id: string;
  title: string;
  description?: string | undefined;
  prompt?: string | undefined;
  action: "llm";
  status: "inbox" | "next" | "in_progress" | "blocked" | "done" | "failed";
  agent_id?: string | undefined;
  cancel_reason?: ("stopped_by_user" | null) | undefined;
  agent_name?: string | undefined;
  run_isolated?: boolean | undefined;
  priority?: number | undefined;
  blocked_by?: Array<string> | undefined;
  todos?: Array<Todo> | undefined;
  parent_task_id?: string | undefined;
  workspace_id: string;
  tags?: Array<string> | undefined;
  plan_id?: string | undefined;
  write_set?: Array<string> | undefined;
  stream?: string | undefined;
  is_join?: boolean | undefined;
  judge_rounds?: number | undefined;
  goal_max_rounds?: number | undefined;
  criteria?: Array<AcceptanceCriterion> | undefined;
  dod?: Array<AcceptanceCriterion> | undefined;
  attempt_count?: number | undefined;
  max_attempts?: (number | null) | undefined;
  effective_max_attempts?: number | undefined;
  approved_logins?: Array<TaskApprovedLogin> | undefined;
  trigger?: TaskTrigger | undefined;
  due?: string | undefined;
  surface?: ("user" | "heartbeat") | undefined;
  source_channel?: string | undefined;
  source_chat_id?: string | undefined;
  session_id?: string | undefined;
  result?: string | undefined;
  artifacts?: Array<string> | undefined;
  owner: string;
  created_by: string;
  created_at: string;
  updated_at: string;
  started_at?: string | undefined;
  completed_at?: string | undefined;
  last_activity_at?: string | undefined;
  assignee_warning?:
    | {
        message: string;
        field: "agent_id";
      }
    | undefined;
  rollup?:
    | Array<{
        agent_id: string;
        label: string;
        status:
          | "inbox"
          | "next"
          | "in_progress"
          | "blocked"
          | "done"
          | "failed";
      }>
    | undefined;
};
type Todo = {
  text: string;
  active_form?: string | undefined;
  status: "pending" | "in_progress" | "completed";
};
type AcceptanceCriterion = {
  id?: string | undefined;
  kind: "check" | "prose" | "behavior";
  judgment: "boolean" | "quantitative" | "artifact";
  provenance?: ("stated" | "workspace" | "floor" | "inferred") | undefined;
  text: string;
  check?:
    | {
        command: string;
        expected_exit_code: number;
      }
    | undefined;
  behavior?:
    | {
        tool: string;
        min_count?: number | undefined;
        max_count?: number | undefined;
        scope?: ("attempt" | "task_session") | undefined;
      }
    | undefined;
  author: {
    kind: "agent" | "user";
    id: string;
  };
  status: "pending" | "met" | "unmet";
  clause_count?: number | undefined;
};
type TaskApprovedLogin = {
  reference: string;
  site: string;
  label: string;
  approved_at: string;
  valid: boolean;
};
type TaskTrigger = {
  type: "manual" | "once" | "recurring";
  config: Partial<
    {
      at_ms: number;
      rrule: string;
      dtstart_ms: number;
      tz: string;
    } & {
      [key: string]: any;
    }
  >;
};
type AppState = {
  onboarding_complete: boolean;
  identity: AppStateIdentity;
  last_doctor_run?: string | undefined;
  last_doctor_score?: number | undefined;
  god_mode_available?: boolean | undefined;
  god_mode_opted_in?: boolean | undefined;
  dev_mode_bypass?: boolean | undefined;
  video_embed_hosts?: Array<string> | undefined;
};
type AppStateIdentity = {
  mode: "local" | "platform";
  edition: "core" | "desktop" | "hosted";
  signed_in: boolean;
  account?: AppStateIdentityAccount | undefined;
  blocked_reason?:
    | (
        | "none"
        | "signed_out"
        | "expired"
        | "revoked"
        | "no_account"
        | "subject_mismatch"
        | "unreachable"
      )
    | undefined;
};
type AppStateIdentityAccount = {
  label: string;
  email_masked: string;
  org: string | null;
};
type DoctorResult = {
  score: number;
  issues: Array<DoctorIssue>;
  checked_at: string;
};
type DoctorIssue = {
  id: string;
  severity: "high" | "medium" | "low";
  title: string;
  description: string;
  recommendation: string;
  action_link?: string | undefined;
  action_label?: string | undefined;
};
type DevicesResponse = {
  pending: Array<DevicePending>;
  paired: Array<DevicePaired>;
};
type DevicePending = {
  device_id: string;
  fingerprint: string;
  pairing_code: string;
  device_name: string;
  created_at: string;
  expires_at: string;
};
type DevicePaired = {
  device_id: string;
  fingerprint: string;
  device_name: string;
  paired_at: string;
  last_seen_at: string;
  status: "active" | "revoked";
};
type AgentToolsResponse = {
  revision: ConfigurationRevision;
  persistence_status?: ConfigurationPersistenceStatus | undefined;
  activation_status?: ConfigurationActivationStatus | undefined;
  changed_fields?: Array<string> | undefined;
  error_stage?: string | undefined;
  message?: string | undefined;
  override_names: Array<string>;
  config: AgentToolsCfg;
  tools: Array<AgentToolEntry>;
  skill_entries: Array<AgentSkillEntry>;
  agent_type?:
    | ("core" | "system" | "Main" | "Subagent" | "subagent_3p")
    | undefined;
};
type AgentToolEntry = {
  name: string;
  configured_policy: "allow" | "ask" | "deny";
  effective_policy: "allow" | "ask" | "deny";
  manifest_tier: "full" | "compressed" | "infra";
};
type ChannelEnabledResponse = {
  id: ChannelId;
  enabled: boolean;
};
type ChannelOutboundRead = {
  outbound: ChannelOutbound;
  revision: string;
  availability: ChannelAvailability;
  start_supported: boolean;
};
type ChannelOutbound = {
  policy: "reply_only" | "agent_may_start";
  targets: Array<string>;
};
type ChannelAvailability = {
  state: "running" | "not_running" | "not_loaded";
  reason?: string | undefined;
};
type ChannelOutboundWriteResponse = {
  outbound: ChannelOutbound;
  revision: string;
  warning?: string | undefined;
};
type ChannelProgramsSetting = {
  allowed: boolean;
  revision: ConfigurationRevision;
};
type ProgramCustomRequest = Partial<{
  display_name: string;
  program_words: Array<string>;
  token_variables: Array<string>;
  network_sites: Array<string>;
  git: ProgramGit;
  identity_check: ProgramIdentityCheck;
  revision: number;
}>;
type ProgramGit = {
  host: string;
  username?: string | undefined;
};
type ProgramIdentityCheck = {
  program_word: string;
  args?: Array<string> | undefined;
  timeout_seconds?: number | undefined;
  max_output_bytes?: number | undefined;
};
type ProgramEntry = {
  id: string;
  kind: "preset" | "custom";
  display_name: string;
  program_words: Array<string>;
  token_variables: Array<string>;
  network_sites: Array<string>;
  git?: ProgramGit | undefined;
  identity_check?: ProgramIdentityCheck | undefined;
  connection: ProgramConnection;
  enabled_agent_ids: Array<string>;
  revision: number;
};
type ProgramConnection = {
  state:
    | "not_connected"
    | "checking"
    | "connected"
    | "saved_not_checked"
    | "check_failed";
  generation: number;
  account_label?: string | undefined;
  checked_at?: string | undefined;
  message?: string | undefined;
};
type ProgramList = {
  entries: Array<ProgramEntry>;
  web_chat_allowed: boolean;
  revision: ConfigurationRevision;
};
type ProgramSettingsUpdate = {
  web_chat_allowed: boolean;
  revision: ConfigurationRevision;
};
type MailboxListResponse = {
  mailboxes: Array<Mailbox>;
};
type Mailbox = {
  agent_id: string;
  enabled: boolean;
  workspace_id: string;
  imap_host?: string | undefined;
  imap_port?: number | undefined;
  smtp_host?: string | undefined;
  smtp_port?: number | undefined;
  username?: string | undefined;
  configured: boolean;
  status?: ("ok" | "degraded") | undefined;
  status_reason?: string | undefined;
  signature_html?: string | undefined;
  sent_folder_name?: string | undefined;
  drafts_folder_name?: string | undefined;
};
type MailFolder = {
  slug: "inbox" | "sent" | "drafts";
  display_name: string;
  total: number;
  unread_count: number | null;
  availability?: ("present" | "absent" | "unknown") | undefined;
  uidvalidity?: (number | null) | undefined;
  mapping_source?:
    | ("override" | "special_use" | "fallback" | "saved" | "none")
    | undefined;
  mapping_metadata?: MailReadMetadata | undefined;
  count_metadata?: MailReadMetadata | undefined;
};
type MailReadMetadata = {
  source: "live" | "memory" | "encrypted_disk" | "none";
  last_validated_at: string | null;
  stale: boolean;
  refresh_needed: boolean;
  notice_code: "cache_unavailable" | null;
  publication_revision: string | null;
};
type MailFolderList = {
  folders: Array<MailFolder>;
  metadata?: MailReadMetadata | undefined;
};
type MailMessagePage = {
  messages: Array<MailMessageSummary>;
  truncated: boolean;
  next_before_uid: number | null;
  next_cursor?: (string | null) | undefined;
  has_more?: boolean | undefined;
  view_limit_reached?: boolean | undefined;
  metadata?: MailReadMetadata | undefined;
};
type MailMessageSummary = {
  message_id: string | null;
  uid: number;
  uidvalidity: number;
  folder: "inbox" | "sent" | "drafts";
  subject: string;
  from: string;
  from_name: string | null;
  to: Array<string>;
  cc: Array<string>;
  date: string | null;
  seen: boolean;
  is_draft: boolean;
  is_omnipus_draft: boolean;
  read_by_agent: boolean;
  message_ref?: string | undefined;
  has_attachments?: boolean | undefined;
};
type MailMessage = {
  message_id: string | null;
  uid: number;
  uidvalidity: number;
  folder: "inbox" | "sent" | "drafts";
  subject: string;
  from: string;
  from_name: string | null;
  to: Array<string>;
  cc: Array<string>;
  date: string | null;
  seen: boolean;
  is_draft: boolean;
  is_omnipus_draft: boolean;
  read_by_agent: boolean;
  reply_to: string | null;
  in_reply_to: string | null;
  references: string | null;
  body_text: string;
  has_html: boolean;
  bcc: Array<string> | null;
  attachments: Array<MailAttachment>;
  message_ref?: string | undefined;
  has_attachments?: boolean | undefined;
  body_markdown: string | null;
  markdown_lossy: boolean;
  draft_cleanup_warning?: (string | null) | undefined;
};
type MailAttachment = {
  part_index: number;
  filename: string;
  content_type: string;
  size_bytes: number;
  reported_size_bytes?: number | undefined;
};
type MailSummaryList = {
  items: Array<MailboxNewMailSummary>;
};
type MailboxNewMailSummary = {
  agent_id: string;
  unseen_total: number;
  watcher_state: "ok" | "error" | "backoff";
  last_error_class: string | null;
  last_success_at: string | null;
  last_seen_uid: number | null;
  next_attempt_at: string | null;
};
type MailSendRequest = {
  to: Array<string>;
  cc?: Array<string> | undefined;
  bcc?: Array<string> | undefined;
  subject: string;
  body_markdown: string;
  in_reply_to?: (string | null) | undefined;
  attachments?: Array<MailAttachmentInput> | undefined;
};
type MailAttachmentInput = {
  filename: string;
  content_type: string;
  data_base64: string;
};
type MailDraftUpdateRequest = {
  to: Array<string>;
  cc?: Array<string> | undefined;
  bcc?: Array<string> | undefined;
  subject: string;
  body_markdown: string;
  uidvalidity: number;
  uid: number;
  attachments?: Array<MailAttachmentInput> | undefined;
  keep_attachment_parts: Array<number>;
};
type MailAttachmentPreviewResponse = {
  kind: "mail_attachment";
  preview_id: string;
  subject: string;
  attachment: MailAttachment;
  text_readable: boolean;
  content_source: MailAttachmentContentSource;
  read_only: true;
};
type MailAttachmentContentSource = {
  byte_url: string;
  isolated_html_url: string | null;
  token: string;
  expires_in_seconds: number;
};
type MailAttachmentSaveResponse = {
  saved: true;
  workspace_id: string;
  entry: LibraryEntry;
  path: string;
  absolute_path: string;
  size_bytes: number;
  audit_status: "recorded" | "disabled" | "failed";
  warning_code: "audit_write_failed" | null;
};
type PackageExportRequest = {
  scope?: ("agents" | "pick" | "workspace" | "everything") | undefined;
  agent_ids: Array<string>;
  plan_id?: string | undefined;
  roots?: Array<PackageElementRef> | undefined;
  exclude?: Array<PackageElementRef> | undefined;
  types?: Array<"memory" | "knowledge" | "files"> | undefined;
};
type PackageElementRef = {
  type: string;
  id: string;
};
type PackageExportPlanRequest = {
  scope: "agents" | "pick" | "workspace" | "everything";
  agent_ids: Array<string>;
  roots?: Array<PackageElementRef> | undefined;
  exclude?: Array<PackageElementRef> | undefined;
  types?: Array<"memory" | "knowledge" | "files"> | undefined;
};
type PackageExportPlan = {
  plan_id: string;
  created_at: string;
  expires_at: string;
  scope: "agents" | "pick" | "workspace" | "everything";
  elements: Array<{
    type: string;
    source_id: string;
    name: string;
    kind: "main" | "worker" | "external_worker";
    files: Array<{
      path: string;
      size: number;
    }>;
    bytes: number;
  }>;
  left_out: Array<{
    type: string;
    reason: string;
    message: string;
    items?: Array<string> | undefined;
    source_id?: string | undefined;
    ref?: string | undefined;
    exclude_effect?: string | undefined;
  }>;
  needs_secrets: Array<{
    name: string;
    used_by: string;
    kind: string;
    used_by_ref?: string | undefined;
  }>;
  disclosures: Array<{
    code: string;
    message: string;
    items?: Array<string> | undefined;
    refs?: Array<string> | undefined;
  }>;
  file_name: string;
  items?: Array<PackageItemRow> | undefined;
  size_estimate_bytes?: number | undefined;
  entry_count?: number | undefined;
};
type PackageItemRow = {
  ref: string;
  kind: string;
  kind_label: string;
  source_id: string;
  name: string;
  action: "export" | "add" | "replace" | "merge" | "removed" | "restore";
  agent_kind?: ("main" | "worker" | "external_worker") | undefined;
  owner?: string | undefined;
  proposed_name?: string | undefined;
  final_name?: string | undefined;
  renamed?: boolean | undefined;
  new_id?: string | undefined;
  workspace_id?: string | undefined;
  target_id?: string | undefined;
  target_name?: string | undefined;
  target_choices?:
    | Array<{
        id: string;
        name: string;
      }>
    | undefined;
  bytes?: number | undefined;
  files?:
    | Array<{
        path: string;
        size: number;
      }>
    | undefined;
  file_count?: number | undefined;
  overwrites?: Array<string> | undefined;
  overwrite_count?: number | undefined;
  counts?: {} | undefined;
  details?: Array<string> | undefined;
  required_by?: Array<string> | undefined;
  requires?: Array<string> | undefined;
  secret_names?: Array<string> | undefined;
  address_check?: boolean | undefined;
  open_target?: ("agent" | "workspace" | "skills" | "mcp_servers") | undefined;
  exclude_effect?: string | undefined;
};
type PackageImportPreview = {
  staging_id: string;
  expires_at: string;
  manifest: PackageManifest;
  will_add: Array<{
    type: string;
    source_id: string;
    source_name: string;
    proposed_name: string;
    renamed: boolean;
  }>;
  skipped_elements: Array<{
    type: string;
    source_id: string;
    name?: string | undefined;
    ref?: string | undefined;
    reason?: string | undefined;
  }>;
  warnings: Array<{
    code: string;
    element_source_id?: string | undefined;
    ref?: string | undefined;
    message: string;
    items?: Array<string> | undefined;
  }>;
  needs_secrets: Array<{
    name: string;
    used_by: string;
    kind: string;
    used_by_ref?: string | undefined;
  }>;
  items?: Array<PackageItemRow> | undefined;
  needs_target_workspace?: boolean | undefined;
  disclosures?:
    | Array<{
        code: string;
        message: string;
        items?: Array<string> | undefined;
        refs?: Array<string> | undefined;
      }>
    | undefined;
  mode?: ("new" | "replace" | "merge") | undefined;
  plan_digest?: string | undefined;
};
type PackageManifest = {
  format: "omnpkg";
  format_version: number;
  scope: "workspace" | "system" | "custom" | "agents" | "pick" | "everything";
  elements: Array<
    {
      type: string;
      schema: number;
      source_id: string;
      name: string;
      files: Array<string>;
      bytes?: number | undefined;
      ref?: string | undefined;
      owner?: string | undefined;
      requires?: Array<string> | undefined;
      executable?: Array<string> | undefined;
    } & {
      [key: string]: any;
    }
  >;
  counts: {};
  files: {};
  source_build: string;
  created_at: string;
  includes_sessions: boolean;
  needs_secrets: Array<{
    name: string;
    used_by: string;
    kind: string;
    used_by_ref?: string | undefined;
  }>;
  left_out?:
    | Array<{
        type: string;
        reason: string;
        message: string;
        items?: Array<string> | undefined;
        source_id?: string | undefined;
        ref?: string | undefined;
      }>
    | undefined;
  selection?:
    | Partial<
        {
          scope: string;
          agent_ids: Array<string>;
          roots: Array<string>;
          exclude: Array<string>;
          types: Array<string>;
        } & {
          [key: string]: any;
        }
      >
    | undefined;
} & {
  [key: string]: any;
};
type PackageImportApplyRequest = {
  mode: "replace" | "merge" | "new";
  workspace_id?: string | undefined;
  plan_digest?: string | undefined;
  decisions?: Array<PackageImportDecision> | undefined;
};
type PackageImportDecision = {
  ref: string;
  action: "add" | "replace" | "merge";
  target_id?: string | undefined;
};
type PackageImportResult = {
  mode: "replace" | "merge" | "new";
  created: Array<{
    type: string;
    source_id: string;
    new_id: string;
    name: string;
    workspace_id: string;
  }>;
  warnings: Array<{
    code: string;
    element_source_id?: string | undefined;
    message: string;
    items?: Array<string> | undefined;
  }>;
  needs_secrets: Array<{
    name: string;
    used_by: string;
    kind: string;
  }>;
  activation: "active" | "pending";
  activation_message?: string | undefined;
  undo_until?: string | undefined;
  items?: Array<PackageItemRow> | undefined;
  disclosures?:
    | Array<{
        code: string;
        message: string;
        items?: Array<string> | undefined;
        refs?: Array<string> | undefined;
      }>
    | undefined;
};
type PackageImportUndoneDetails = {
  staging_id: string;
  removed_with_work?: Array<PackageImportRemovedAgent> | undefined;
  leftovers?: Array<string> | undefined;
  leftover_count?: number | undefined;
  failed_step?: string | undefined;
  agent_id?: string | undefined;
  removed_items?: Array<PackageItemRow> | undefined;
  failed_ref?: string | undefined;
  reason?: string | undefined;
  deferred?: boolean | undefined;
} & {
  [key: string]: any;
};
type PackageImportRemovedAgent = {
  new_id: string;
  name: string;
  sessions_deleted: number;
  sessions_kept_shared: number;
  tasks_unassigned: number;
  workspaces_updated: number;
  delegation_lines_removed: number;
};
type PackageImportPlanRequest = {
  mode: "new" | "replace" | "merge";
  decisions?: Array<PackageImportDecision> | undefined;
};
type PackageImportUndoResult = {
  staging_id: string;
  warnings?:
    | Array<{
        code: string;
        element_source_id?: string | undefined;
        message: string;
        items?: Array<string> | undefined;
      }>
    | undefined;
  removed_items: Array<PackageItemRow>;
  leftovers?: Array<string> | undefined;
  leftover_count?: number | undefined;
  kept_items: Array<{
    ref: string;
    kind: string;
    name: string;
    target_id?: string | undefined;
    holds?: string | undefined;
    reason:
      | "changed_since_import"
      | "changed_during_undo"
      | "holds_changed_item"
      | "final_state_not_recorded"
      | "removal_interrupted"
      | "too_many_parts"
      | "no_change_check"
      | "unverified_item";
  }>;
};
type PackageImportState = {
  state:
    | "staging"
    | "applying"
    | "committed"
    | "undone"
    | "partly_undone"
    | "expired";
  result?: PackageImportResult | undefined;
  undo_until?: string | undefined;
};
type PackageImportList = {
  imports: Array<PackageImportSummary>;
};
type PackageImportSummary = {
  id: string;
  imported_at: string;
  undo_until: string;
  state: "applying" | "committed" | "undone" | "partly_undone" | "expired";
  counts: {};
};
type OperationResult = {
  success: boolean;
  error?: string | undefined;
  validation?: ProviderValidation | undefined;
};
type ToolApprovalResponse = {
  approval_id: string;
  action:
    | "deny"
    | "allow_once"
    | "allow_for"
    | "cancel"
    | "approve_version"
    | "approve_version_allow_for";
  scope?: ("exact" | "prefix") | undefined;
  status: "ok";
  grant_recorded?: boolean | undefined;
  expires_at?: string | undefined;
  applied?: ToolApprovalApplied | undefined;
  not_applied_reason?: string | undefined;
};
type ToolApprovalApplied = {
  call_released: boolean;
  timed_allowance: boolean;
  trust_approved: boolean;
};
type UploadFilesResponse = {
  files: Array<UploadedFile>;
};
type UploadedFile = {
  name: string;
  path: string;
  size: number;
  content_type: string;
  ref?: string | undefined;
};
type ActivityEventsResponse = {
  events: Array<ActivityEvent>;
  warning?: string | undefined;
};
type ActivityEvent = {
  id: string;
  type: "session_start" | "task_created" | "task_updated";
  agent_id?: string | undefined;
  agent_name?: string | undefined;
  timestamp: string;
  summary?: string | undefined;
};
type RotateTokenResponse = {
  token: BearerToken;
};
type BearerToken = string;
type WorkspaceInstructionsRequest = {
  content: string;
  revision: ConfigurationRevision;
};
type WorkspaceInstructionsResponse = {
  content: string;
  revision: ConfigurationRevision;
};
type TaskCreateRequest = {
  title: string;
  prompt?: string | undefined;
  description?: string | undefined;
  action: "llm";
  agent_id?: string | undefined;
  run_isolated?: boolean | undefined;
  priority?: number | undefined;
  approved_login_references?: Array<string> | undefined;
  trigger?: TaskTrigger | undefined;
  blocked_by?: Array<string> | undefined;
  todos?: Array<Todo> | undefined;
  parent_task_id?: string | undefined;
  workspace_id: string;
  tags?: Array<string> | undefined;
  plan_id?: string | undefined;
  write_set?: Array<string> | undefined;
  stream?: string | undefined;
  is_join?: boolean | undefined;
  criteria?: Array<AcceptanceCriterionInput> | undefined;
  dod?: Array<AcceptanceCriterionInput> | undefined;
  max_attempts?: (number | null) | undefined;
  due?: string | undefined;
  surface?: ("user" | "heartbeat") | undefined;
  source_channel?: string | undefined;
  source_chat_id?: string | undefined;
};
type AcceptanceCriterionInput = {
  id?: string | undefined;
  kind?: ("check" | "prose" | "behavior") | undefined;
  judgment?: ("boolean" | "quantitative" | "artifact") | undefined;
  provenance?: ("stated" | "workspace" | "floor" | "inferred") | undefined;
  text: string;
  check?:
    | {
        command: string;
        expected_exit_code: number;
      }
    | undefined;
  behavior?:
    | {
        tool: string;
        min_count?: number | undefined;
        max_count?: number | undefined;
        scope?: ("attempt" | "task_session") | undefined;
      }
    | undefined;
  author: {
    kind: "agent" | "user";
    id: string;
  };
  status: "pending" | "met" | "unmet";
  clause_count?: number | undefined;
};
type TaskUpdateRequest = Partial<{
  title: string;
  run_isolated: boolean;
  description: string;
  prompt: string;
  status: "inbox" | "next" | "in_progress" | "blocked" | "done" | "failed";
  agent_id: string;
  priority: number;
  blocked_by: Array<string>;
  todos: Array<Todo>;
  approved_login_references: Array<string>;
  trigger: TaskTrigger;
  due: string;
  clear_due: boolean;
  tags: Array<string>;
  plan_id: string;
  write_set: Array<string>;
  stream: string;
  is_join: boolean;
  criteria: Array<AcceptanceCriterionInput>;
  dod: Array<AcceptanceCriterionInput>;
  max_attempts: number | null;
  surface: "user" | "heartbeat";
  result: string;
  artifacts: Array<string>;
  started_at: string;
  completed_at: string;
}>;
type TaskOccurrenceSet = {
  task_id: string;
  occurrences_ms: Array<number>;
  day_buckets: Array<DayBucket>;
  occurrence_runs?:
    | Array<{
        occurrence_ms: number;
        status: "in_progress" | "done" | "failed" | "skipped" | "missed";
        run_id: string;
        session_id: string;
        has_result: boolean;
      }>
    | undefined;
  truncated: boolean;
};
type DayBucket = {
  day_start_ms: number;
  day_end_ms: number;
  count: number;
  first_ms: number;
  interval_ms: number | null;
  run_counts?:
    | {
        scheduled: number;
        in_progress: number;
        done: number;
        failed: number;
        skipped: number;
      }
    | undefined;
};
type SkillCopyRequest = {
  new_id: string;
  category?: SkillCategory | undefined;
};
type ToolApprovalActionRequest = {
  action:
    | "deny"
    | "allow_once"
    | "allow_for"
    | "cancel"
    | "approve_version"
    | "approve_version_allow_for";
  duration?: ApprovalAllowDuration | undefined;
  scope?: ("exact" | "prefix") | undefined;
};
type ApprovalAllowDuration = "1h" | "3h" | "1d";
type ChannelConfigureRequest = Partial<
  {
    instance_id: string;
    identity: ChannelIdentity;
    token: string;
    bot_token: string;
    app_id: string;
    app_secret: string;
    webhook_secret: string;
    imap_host: string;
    imap_port: number;
    smtp_host: string;
    smtp_port: number;
    username: string;
    password: string;
    allow_from: Array<string>;
  } & {
    [key: string]: any;
  }
>;
type CliDetect = {
  claude: CliDetectEntry;
  codex: CliDetectEntry;
  opencode: CliDetectEntry;
};
type CliDetectEntry = {
  installed: boolean;
  path?: (string | null) | undefined;
  link_path?: (string | null) | undefined;
  source?: ("path" | "well-known" | null) | undefined;
};
type CliPresetView = {
  path: string;
  preset_args: string;
  detected: CliDetectEntry;
};
type ThirdPartyAgentSettings = {
  clis: Partial<{
    "claude-code": CliPreset;
    codex: CliPreset;
    opencode: CliPreset;
  }>;
};
type CliPreset = {
  path: string;
  preset_args: string;
};
type ThirdPartyAgentSettingsView = {
  clis: {
    "claude-code": CliPresetView;
    codex: CliPresetView;
    opencode: CliPresetView;
  };
};
type CliValidateRequest = {
  cli: ExternalCliTool;
  cli_path: string;
};
type Schedule = {
  id: string;
  name: string;
  enabled: boolean;
  owner_agent_id: string;
  created_by?: string | undefined;
  trigger: ScheduleTrigger;
  message: string;
  run_isolated?: boolean | undefined;
  session_id?: string | undefined;
  state: ScheduleState;
  runs?: Array<ScheduleRunRecord> | undefined;
  created_at_ms: number;
  updated_at_ms: number;
};
type ScheduleTrigger = {
  kind: "at" | "every" | "cron";
  cron_expr?: string | undefined;
  every_ms?: number | undefined;
  at_ms?: number | undefined;
};
type ScheduleState = Partial<{
  next_run_at_ms: number;
  last_run_at_ms: number;
  last_status: string;
  last_error: string;
  consecutive_failures: number;
  running: boolean;
}>;
type ScheduleRunRecord = {
  ran_at_ms: number;
  status: "ok" | "error" | "skipped" | "timeout";
  error?: string | undefined;
  session_id?: string | undefined;
  duration_ms?: number | undefined;
};
type ScheduleCreate = {
  name: string;
  owner_agent_id: string;
  trigger: ScheduleTrigger;
  message: string;
  run_isolated?: boolean | undefined;
  enabled?: boolean | undefined;
};
type ScheduleUpdate = Partial<{
  name: string;
  owner_agent_id: string;
  trigger: ScheduleTrigger;
  message: string;
  run_isolated: boolean;
  enabled: boolean;
}>;
type ScheduleList = {
  schedules: Array<Schedule>;
};
type NotificationList = {
  items: Array<{
    id: string;
    type: NotificationKind;
    category: "needs_you" | "tasks_plans" | "system_wide";
    severity: "info" | "success" | "warning" | "error" | "needs_you";
    title: string;
    body?: string | undefined;
    read: boolean;
    resolved_at_ms?: number | undefined;
    created_at_ms: number;
    updated_at_ms?: number | undefined;
    revision: number;
    workspace_id?: string | undefined;
    target: {
      screen:
        | "chat"
        | "task"
        | "plan"
        | "agent"
        | "providers_settings"
        | "performance_settings"
        | "knowledge_base";
      workspace_id?: string | undefined;
      session_id?: string | undefined;
      task_id?: string | undefined;
      run_id?: string | undefined;
      plan_id?: string | undefined;
      agent_id?: string | undefined;
      root_path?: string | undefined;
      collection_id?: string | undefined;
      provider_id?: string | undefined;
    };
    provider_id?: string | undefined;
    provider?: string | undefined;
    affected_chat_count?: number | undefined;
    causes?:
      | Array<{
          provider: string;
          reason: FailureReason;
        }>
      | undefined;
    causes_omitted?: number | undefined;
    agent_id?: string | undefined;
  }>;
  unread_count: number;
  revision: number;
};
type NotificationKind =
  | "approval_requested"
  | "question_asked"
  | "goal_paused"
  | "task_started"
  | "task_finished"
  | "task_failed"
  | "schedule_finished"
  | "schedule_failed"
  | "goal_reached"
  | "goal_given_up"
  | "provider_unreachable"
  | "provider_error"
  | "provider_quota_exhausted"
  | "provider_rate_limited"
  | "provider_connections_failing"
  | "connection_restored"
  | "resources_low"
  | "concurrency_reduced"
  | "knowledge_drift";
type FailureReason =
  | "dns_failure"
  | "connection_refused"
  | "network_unreachable"
  | "tls_failure"
  | "timed_out"
  | "connection_dropped"
  | "http_status"
  | "invalid_response"
  | "unknown";
type NotificationPreferences = {
  revision: number;
  load_state: "ok" | "defaults" | "unreadable";
  catalogue: Array<{
    kind: NotificationKind;
    category: "needs_you" | "tasks_plans" | "system_wide";
    workspace_overridable: boolean;
    default_notify: boolean;
    default_popup: boolean;
    notify_locked: boolean;
    popup_locked: boolean;
  }>;
  global: {};
  workspaces: {};
};
type NotificationPreferencesConflict = {
  error: string;
  code: "preferences_changed" | "preferences_unreadable";
  current?: NotificationPreferences | undefined;
};
type Workspace = {
  delegation?: Array<WorkspaceDelegationEdge> | undefined;
  revision: ConfigurationRevision;
  persistence_status?: ConfigurationPersistenceStatus | undefined;
  activation_status?: ConfigurationActivationStatus | undefined;
  changed_fields?: Array<string> | undefined;
  error_stage?: string | undefined;
  message?: string | undefined;
  id: string;
  name: string;
  description?: string | undefined;
  status: "active" | "archived";
  pinned: boolean;
  pin_order: number;
  core_team?: Array<string> | undefined;
  mounts?:
    | Array<{
        name: string;
        host_path: string;
        status?: ("ok" | "broken") | undefined;
      }>
    | undefined;
  task_count: number;
  is_default?: boolean | undefined;
  setup_pending?: boolean | undefined;
  created_at: string;
  updated_at: string;
  owner?: string | undefined;
  member_configs?: {} | undefined;
  admin_main_session_id?: string | undefined;
};
type WorkspaceDelegationEdge = {
  from_agent: string;
  to_agent: string;
  modes?: Array<"direct" | "task"> | undefined;
  depth?: number | undefined;
};
type WorkspaceMemberConfig = Partial<{
  main_session_id: string;
  main_session_error: string;
  heartbeat: WorkspaceMemberHeartbeat;
  hidden_from_sidebar: boolean;
}>;
type WorkspaceMemberHeartbeat = Partial<{
  enabled: boolean;
  interval_minutes: number;
  body: string;
}>;
type MemorySettings = Partial<{
  auto_recap_enabled: boolean;
  idle_timeout_minutes: number;
  bootstrap_recap_enabled: boolean;
  bootstrap_recap_max_per_minute: number;
  recap_model: string;
  recap_fallback_models: Array<FallbackModel>;
  recap_provider: string;
  recap_reasoning_effort: string;
  recap_max_output_tokens: number;
  recap_input_tokens: number;
  recap_summary_words: number;
  recap_list_items: number;
  recap_fallback_context_chars: number;
  recap_timeout_seconds: number;
  recap_stream_retries: number;
  recap_retry_pause_ms: number;
  recap_chars_per_token: number;
  bootstrap_recap_min_spacing_seconds: number;
}>;
type WorkspaceUpdateRequest = {
  revision: ConfigurationRevision;
  delegation?: Array<WorkspaceDelegationEdge> | undefined;
  name?: string | undefined;
  description?: string | undefined;
  status?: ("active" | "archived") | undefined;
  pinned?: boolean | undefined;
  pin_order?: number | undefined;
  core_team?: Array<string> | undefined;
  member_configs?: {} | undefined;
};
type WorkspaceDelegation = {
  revision: ConfigurationRevision;
  persistence_status?: ConfigurationPersistenceStatus | undefined;
  activation_status?: ConfigurationActivationStatus | undefined;
  changed_fields?: Array<string> | undefined;
  error_stage?: string | undefined;
  message?: string | undefined;
  workspace_id: string;
  edges: Array<WorkspaceDelegationEdge>;
  team?: Array<string> | undefined;
  default_depth: number;
};
type WorkspaceDelegationUpdateRequest = {
  revision: ConfigurationRevision;
  edges: Array<WorkspaceDelegationEdge>;
};
type Plan = {
  id: string;
  workspace_id: string;
  title: string;
  objective?: string | undefined;
  description?: string | undefined;
  state: "draft" | "approved" | "running" | "done" | "failed";
  plan_phase?:
    | (
        | "dispatching"
        | "judging"
        | "synthesizing"
        | "idle"
        | "awaiting_supervision"
        | "stalled"
      )
    | undefined;
  last_unmet_terminal_signature?: string | undefined;
  owner_session_id?: string | undefined;
  failed_reason?:
    | (
        | "judge_rounds_exhausted"
        | "stopped_by_user"
        | "idle_expired"
        | "dod_unreachable"
        | "supervision_unavailable"
      )
    | undefined;
  supervision?:
    | Partial<{
        wake_at: string;
        wake_error: string;
        attempts: number;
        correction_rounds: number;
        session_id: string;
      }>
    | undefined;
  source_channel?: string | undefined;
  source_chat_id?: string | undefined;
  owner_agent_id: string;
  dod?: Array<AcceptanceCriterion> | undefined;
  rationale?: string | undefined;
  bounds?:
    | Partial<{
        plan_judge_max_rounds: number;
        idle_expiry_days: number;
        supervision_turn_timeout_seconds: number;
        supervision_max_attempts: number;
      }>
    | undefined;
  judge_rounds?: number | undefined;
  active_loop?: boolean | undefined;
  paused_reason?: string | undefined;
  last_activity_at?: string | undefined;
  progress?: number | undefined;
  owner: string;
  created_by: string;
  created_at: string;
  updated_at: string;
  approved_at?: string | undefined;
  started_at?: string | undefined;
  completed_at?: string | undefined;
};
type PlanCreateRequest = {
  workspace_id: string;
  title: string;
  objective?: string | undefined;
  description?: string | undefined;
  owner_agent_id: string;
  dod?: Array<AcceptanceCriterionInput> | undefined;
  rationale?: string | undefined;
  bounds?:
    | Partial<{
        plan_judge_max_rounds: number;
        idle_expiry_days: number;
        supervision_turn_timeout_seconds: number;
        supervision_max_attempts: number;
      }>
    | undefined;
};
type PlanUpdateRequest = Partial<{
  title: string;
  objective: string;
  description: string;
  state: "draft" | "approved" | "running" | "done" | "failed";
  owner_agent_id: string;
  dod: Array<AcceptanceCriterionInput>;
  bounds: Partial<{
    plan_judge_max_rounds: number;
    idle_expiry_days: number;
    supervision_turn_timeout_seconds: number;
    supervision_max_attempts: number;
  }>;
}>;
type PlanListResponse = {
  plans: Array<Plan>;
  total: number;
};
type AgentTokenEntry = {
  agent_id: string;
  agent_name: string;
  tokens_in: number;
  tokens_out: number;
  tokens_total: number;
  tokens_cache_read?: number | undefined;
  tokens_cache_write?: number | undefined;
  cache_hit_ratio?: (number | null) | undefined;
  by_model?: {} | undefined;
};
type TokenUsageSummary = {
  agents: Array<AgentTokenEntry>;
  period_start: string;
  period_end: string;
  tokens_cache_read?: number | undefined;
  tokens_cache_write?: number | undefined;
  by_model?: {} | undefined;
  by_provider?: {} | undefined;
  unpriced_tokens?: number | undefined;
  subscription_tokens?: number | undefined;
  partial?: boolean | undefined;
  partial_error_count?: number | undefined;
};
type SessionMessage =
  | SessionMessageProgress
  | SessionMessageCheckpoint
  | SessionMessageArtifact
  | SessionMessageBlocker
  | SessionMessageQuestion
  | SessionMessageError
  | SessionMessageHandback
  | SessionMessageRevisionEntry
  | SessionMessageGoalStatus
  | SessionMessageSteer
  | SessionMessageRespond;
type SessionMessageProgress = {
  message_id: string;
  session_id: string;
  parent_session_id?: (string | null) | undefined;
  generation?: number | undefined;
  direction: "child_to_parent";
  kind: "progress";
  depth: number;
  created_at: string;
  sender_identity: string;
  untrusted_origin: boolean;
  text: string;
  pct?: number | undefined;
};
type SessionMessageCheckpoint = {
  message_id: string;
  session_id: string;
  parent_session_id?: (string | null) | undefined;
  generation?: number | undefined;
  direction: "child_to_parent";
  kind: "checkpoint";
  depth: number;
  created_at: string;
  sender_identity: string;
  untrusted_origin: boolean;
  summary: string;
  result_so_far?: string | undefined;
  commit_ref?: string | undefined;
};
type SessionMessageArtifact = {
  message_id: string;
  session_id: string;
  parent_session_id?: (string | null) | undefined;
  generation?: number | undefined;
  direction: "child_to_parent";
  kind: "artifact";
  depth: number;
  created_at: string;
  sender_identity: string;
  untrusted_origin: boolean;
  paths: Array<string>;
  note?: string | undefined;
};
type SessionMessageBlocker = {
  message_id: string;
  session_id: string;
  parent_session_id?: (string | null) | undefined;
  generation?: number | undefined;
  direction: "child_to_parent";
  kind: "blocker";
  depth: number;
  created_at: string;
  sender_identity: string;
  untrusted_origin: boolean;
  text: string;
  severity: "low" | "medium" | "high";
  correlation_id?: string | undefined;
};
type SessionMessageQuestion = {
  message_id: string;
  session_id: string;
  parent_session_id?: (string | null) | undefined;
  generation?: number | undefined;
  direction: "child_to_parent";
  kind: "question";
  depth: number;
  created_at: string;
  sender_identity: string;
  untrusted_origin: boolean;
  text: string;
  correlation_id: string;
};
type SessionMessageError = {
  message_id: string;
  session_id: string;
  parent_session_id?: (string | null) | undefined;
  generation?: number | undefined;
  direction: "child_to_parent";
  kind: "error";
  depth: number;
  created_at: string;
  sender_identity: string;
  untrusted_origin: boolean;
  text: string;
  fatal: boolean;
};
type SessionMessageHandback = {
  message_id: string;
  session_id: string;
  parent_session_id?: (string | null) | undefined;
  generation?: number | undefined;
  direction: "child_to_parent";
  kind: "handback";
  depth: number;
  created_at: string;
  sender_identity: string;
  untrusted_origin: boolean;
  result_so_far: string;
  artifacts: Array<string>;
  open_questions: Array<string>;
  mode: "final" | "pause";
};
type SessionMessageRevisionEntry = {
  message_id: string;
  session_id: string;
  parent_session_id?: (string | null) | undefined;
  generation?: number | undefined;
  direction: "engine";
  kind: "revision_entry";
  depth: number;
  created_at: string;
  sender_identity: string;
  untrusted_origin: boolean;
  revision: RevisionEntry;
};
type RevisionEntry = {
  revision_id: string;
  plan_id: string;
  generation: number;
  verb: "append" | "supersede" | "targeted_retry" | "abandon";
  falsified_assumption: string;
  tail_adds: Array<{
    member_id: string;
    blocked_by?: Array<string> | undefined;
  }>;
  superseded_member_id?: string | undefined;
  retried_member_id?: string | undefined;
  reason: string;
  created_at: string;
};
type SessionMessageGoalStatus = {
  message_id: string;
  session_id: string;
  parent_session_id?: (string | null) | undefined;
  generation?: number | undefined;
  direction: "session_to_ui" | "session_to_parent";
  kind: "goal_status";
  depth: number;
  created_at: string;
  sender_identity: string;
  untrusted_origin: boolean;
  condition: "met" | "not_met" | "waiting_on_user";
  evidence?:
    | Array<
        Partial<{
          criterion: string;
          met: boolean;
          note: string;
        }>
      >
    | undefined;
  goal_id: string;
};
type SessionMessageSteer = {
  message_id: string;
  session_id: string;
  parent_session_id?: (string | null) | undefined;
  generation?: number | undefined;
  direction: "parent_to_child";
  kind: "steer";
  depth: number;
  created_at: string;
  sender_identity: string;
  untrusted_origin: boolean;
  text: string;
  correlation_id?: string | undefined;
};
type SessionMessageRespond = {
  message_id: string;
  session_id: string;
  parent_session_id?: (string | null) | undefined;
  generation?: number | undefined;
  direction: "parent_to_child";
  kind: "respond";
  depth: number;
  created_at: string;
  sender_identity: string;
  untrusted_origin: boolean;
  text: string;
  correlation_id: string;
};
type Goal = {
  goal_id: string;
  owner_kind: "session" | "task";
  owner_id: string;
  source: "chat_compiled" | "task_explicit" | "plan_dod";
  prompt: string;
  definition?: string | undefined;
  criteria: Array<AcceptanceCriterion>;
  dod: Array<AcceptanceCriterion>;
  max_rounds: number;
  round: number;
  attempts_used: number;
  state: "defining" | "active" | "met" | "exhausted" | "expired" | "cleared";
  created_at: string;
  started_at?: string | undefined;
  last_activity_at: string;
  active_session_id?: string | undefined;
  latest_reason?: string | undefined;
  terminal_reason?: string | undefined;
  latest_claim?:
    | {
        status: "met" | "blocked" | "waiting_on_user";
        evidence?: string | undefined;
        claimed_at: string;
      }
    | undefined;
  latest_verdict?: JudgeVerdict | undefined;
  superseded_criteria?:
    | Array<{
        superseded_at: string;
        criteria: Array<AcceptanceCriterion>;
        dod: Array<AcceptanceCriterion>;
      }>
    | undefined;
  terminal_history?:
    | Array<{
        state: "met" | "exhausted" | "expired" | "cleared";
        terminal_reason?: string | undefined;
        verdict?: JudgeVerdict | undefined;
        ended_at: string;
        attempts_used?: number | undefined;
        round?: number | undefined;
      }>
    | undefined;
  zero_output_pushes: number;
  question_rounds_used: number;
  route_channel?: string | undefined;
  route_chat_id?: string | undefined;
};
type PlanRestartResponse = {
  plan: Plan;
  new_session_id: string;
  generation: number;
  resumed_from?: (string | null) | undefined;
};
type DelegateActionRequest =
  | DelegateRunAction
  | DelegateStatusAction
  | DelegateInboxAction
  | DelegateInboxAckAction
  | DelegateSteerAction
  | DelegateRespondAction
  | DelegateStopAllAction
  | DelegateClearGoalAction
  | DelegateResumeAction
  | DelegateRedirectAction
  | DelegatePeekAction;
type DelegateRunAction = {
  action: "run";
  target_agent_id: string;
  task: string;
  label?: string | undefined;
  critical?: boolean | undefined;
  snapshot?:
    | Partial<{
        references: Array<string>;
        notes: string;
      }>
    | undefined;
  goal?: Goal | undefined;
  isolation?:
    | {
        repo: string;
      }
    | undefined;
};
type DelegateStatusAction = {
  action: "status";
  session_id: string;
};
type DelegateInboxAction = {
  action: "inbox";
  session_id: string;
  since_cursor?: string | undefined;
  max?: number | undefined;
};
type DelegateInboxAckAction = {
  action: "inbox_ack";
  session_id: string;
  message_ids: Array<string>;
};
type DelegateSteerAction = {
  action: "steer";
  session_id: string;
  text: string;
  correlation_id?: string | undefined;
};
type DelegateRespondAction = {
  action: "respond";
  session_id: string;
  text: string;
  correlation_id: string;
};
type DelegateStopAllAction = {
  action: "stop_all";
  session_id: string;
};
type DelegateClearGoalAction = {
  action: "clear_goal";
  session_id: string;
};
type DelegateResumeAction = {
  action: "resume";
  session_id: string;
  text?: string | undefined;
};
type DelegateRedirectAction = {
  action: "redirect";
  session_id: string;
  text: string;
};
type DelegatePeekAction = {
  action: "peek";
  session_id: string;
};
type DelegateStatusResponse = {
  session: SessionLifecycleRecord;
  last_checkpoint?:
    | Partial<{
        summary: string;
        result_so_far: string;
        commit_ref: string;
        created_at: string;
      }>
    | undefined;
  last_progress?:
    | Partial<{
        text: string;
        pct: number;
        created_at: string;
      }>
    | undefined;
  unacked_count: number;
  isolation_path?: string | undefined;
  isolation_branch?: string | undefined;
  isolation_changed?: boolean | undefined;
};
type SessionLifecycleRecord = {
  session_id: string;
  generation: number;
  resumed_from?: (string | null) | undefined;
  state:
    | "queued"
    | "running"
    | "needs_input"
    | "stopped"
    | "completed"
    | "failed";
  terminal: boolean;
  owner_scope_kind: "parent_session" | "plan" | "human";
  owner_scope_id?: string | undefined;
  owns_plan_id?: string | undefined;
  goal_ref?: string | undefined;
  workspace_id: string;
  agent_id: string;
  is_3p: boolean;
  last_checkpoint_ref?: string | undefined;
  undelivered_message_ids: Array<string>;
  needs_input?:
    | {
        correlation_id: string;
        ttl_deadline: string;
        reconstructable: boolean;
      }
    | undefined;
  failed_reason?: string | undefined;
  created_at: string;
  updated_at: string;
  origin?:
    | {
        kind:
          | "delegate"
          | "task"
          | "chat"
          | "channel"
          | "main"
          | "scheduled"
          | "heartbeat"
          | "verifier"
          | "plan"
          | "human";
        call_id?: string | undefined;
        task_id?: string | undefined;
      }
    | undefined;
  steered_by?:
    | {
        steering_session_id: string;
        root_session_id: string;
        reporting_target?:
          | Partial<{
              session_id: string;
              channel: string;
              chat_id: string;
            }>
          | undefined;
        authorization: {
          mode: "direct" | "task";
          remaining_depth: number;
        };
        tool_exclusions?: Array<string> | undefined;
      }
    | undefined;
  stop?:
    | {
        at: string;
        generation: number;
        by: Partial<{
          kind: "agent" | "human";
          id: string;
        }>;
      }
    | undefined;
};
type DelegateInboxResponse = {
  messages: Array<SessionMessage>;
  has_more: boolean;
  next_cursor?: string | undefined;
  not_delivered?: DelegateNotDeliveredSummary | undefined;
};
type DelegateNotDeliveredSummary = {
  count: number;
  last_reason:
    | "rate_limited"
    | "body_too_large"
    | "question_blocker_ceiling"
    | "unacked_cap";
  last_kind: string;
  last_at: string;
};
type MessageParentRequest =
  | MessageParentProgress
  | MessageParentCheckpoint
  | MessageParentArtifact
  | MessageParentBlocker
  | MessageParentQuestion
  | MessageParentHandback;
type MessageParentProgress = {
  kind: "progress";
  message_id?: string | undefined;
  text: string;
  pct?: number | undefined;
};
type MessageParentCheckpoint = {
  kind: "checkpoint";
  message_id?: string | undefined;
  summary: string;
  result_so_far?: string | undefined;
  commit_ref?: string | undefined;
};
type MessageParentArtifact = {
  kind: "artifact";
  message_id?: string | undefined;
  paths: Array<string>;
  note?: string | undefined;
};
type MessageParentBlocker = {
  kind: "blocker";
  message_id?: string | undefined;
  text: string;
  severity: "low" | "medium" | "high";
};
type MessageParentQuestion = {
  kind: "question";
  message_id?: string | undefined;
  text: string;
  correlation_id?: string | undefined;
};
type MessageParentHandback = {
  kind: "handback";
  message_id?: string | undefined;
  result_so_far: string;
  artifacts?: Array<string> | undefined;
  open_questions?: Array<string> | undefined;
  mode: "final" | "pause";
};
type SecretNameEntry = {
  reference: string;
  kind:
    | "provider_key"
    | "mcp_env"
    | "channel_credential"
    | "mailbox_password"
    | "agent_private"
    | "program"
    | "website_login"
    | "unbound";
  version: number;
  recipient: {
    kind:
      | "provider_key"
      | "mcp_env"
      | "channel_credential"
      | "mailbox_password"
      | "agent_private"
      | "program"
      | "website_login"
      | "website_step"
      | "unbound";
    lines: Array<string>;
    program_id?: string | undefined;
  };
  owner?: agent | undefined;
  site?: string | undefined;
  label?: string | undefined;
  username?: string | undefined;
  consumers: Array<string>;
  state: "stored" | "selected" | "superseded";
  available_in_channel_turns?: boolean | undefined;
};
type agent = {
  workspace_id: string;
  agent_id: string;
};
type Room = {
  id: string;
  workspace_id: string;
  kind: "team" | "squad" | "adhoc";
  name: string;
  members: Array<string>;
  muted: Array<string>;
  paused: boolean;
  generation: number;
  origin_session_id?: string | undefined;
  read_only_reason?: string | undefined;
  hidden: boolean;
  allocated_cost_micro_usd: number;
  allocated_cost_unpriced: boolean;
  needs_attention: boolean;
  invitation_context_status?: RoomInvitationStatus | undefined;
  invitation_context?: RoomInvitationContext | undefined;
};
type RoomInvitationStatus = "generating" | "ready" | "unavailable";
type RoomInvitationContext = {
  status: RoomInvitationStatus;
  text?: string | undefined;
  author_agent_id: string;
  generated_at?: string | undefined;
  cost_micro_usd?: number | undefined;
  cost_unpriced?: boolean | undefined;
};
type RoomHistoryResponse = {
  entries: Array<{
    id: string;
    room_id: string;
    seq: number;
    client_message_id?: string | undefined;
    author: {
      kind: "user" | "agent";
      agent_id?: string | undefined;
    };
    text: string;
    attachments?: Array<items> | undefined;
    addressees: Array<string>;
    after_pause: boolean;
    deliveries: Array<{
      agent_id: string;
      request_id: string;
      state:
        | "recorded"
        | "awaiting_approval"
        | "admitted"
        | "held"
        | "working"
        | "waiting_on_user"
        | "answered"
        | "refused"
        | "failed"
        | "interrupted"
        | "unavailable"
        | "cancelled"
        | "unknown";
      reason?: string | undefined;
    }>;
    timestamp: string;
  }>;
  has_older: boolean;
  next_before_seq?: number | undefined;
};
type items = {
  type: "image" | "audio" | "video" | "file";
  url: string;
  filename: string;
  content_type: string;
  caption?: string | undefined;
  page_number?: number | undefined;
  library_ref?:
    | {
        workspace_id: string;
        path: string;
      }
    | undefined;
};
type AgentDependencyList = {
  agent_id: string;
  dependencies: Array<AgentDependency>;
};
type AgentDependency = {
  workspace_id: string;
  kind:
    | "channel_main_agent"
    | "people_row"
    | "mailbox"
    | "private_secret"
    | "room";
  id: string;
  label: string;
};

export const PlatformAuthStartRequest = z.object({
  method: z.enum(["google", "email"]),
});
export const PlatformAuthStartResponse = z.object({
  authorize_url: z.string().url(),
  state: z.string().min(1),
});
export const ErrorResponse = z
  .object({
    error: z.string(),
    code: z.string().optional(),
    field: z.string().optional(),
    details: z.object({}).partial().passthrough().optional(),
  })
  .passthrough();
export const PlatformAuthClaimRequest = z.object({ state: z.string().min(1) });
export const AuthSessionResponse = z.object({ username: z.string().min(1) });
export const LoginRequest = z.object({
  username: z.string().min(1),
  password: z.string().min(1).max(72),
});
export const LoginResponse = z.object({
  username: z.string(),
  warning: z.string().optional(),
});
export const BrowserInspectRequest = z.object({
  session_id: z.string().min(1).max(255),
  agent_id: z.string().min(1).max(128),
  x: z.number().gte(0),
  y: z.number().gte(0),
});
export const BrowserInspectResponse = z.object({
  ok: z.boolean(),
  tag: z.string().max(64).optional(),
  text: z.string().max(8192).optional(),
  html: z.string().max(16384).optional(),
  reason: z.string().max(256).optional(),
});
export const BrowserSession: z.ZodType<BrowserSession> = z.object({
  id: z.string().regex(/^[A-Za-z0-9_-]{16}$/),
  label: z.string().min(1).max(64),
  device_kind: z.enum(["desktop", "phone", "tablet", "unknown"]),
  signed_in_at: z.string().datetime({ offset: true }),
  last_used_at: z.string().datetime({ offset: true }).optional(),
  expires_at: z.string().datetime({ offset: true }),
  current: z.boolean(),
});
export const BrowserSessionList: z.ZodType<BrowserSessionList> = z.object({
  sessions: z.array(BrowserSession).max(10),
  max_sessions: z.number().int().gte(10).lte(10),
});
export const BrowserSessionsSignOutOthersResponse = z.object({
  ended: z.number().int().gte(0).lte(9),
});
export const ValidateTokenResponse = z
  .object({ username: z.string() })
  .passthrough();
export const ChangePasswordRequest = z.object({
  current_password: z.string().min(1).max(72),
  new_password: z.string().min(8).max(72),
});
export const ProviderValidation: z.ZodType<ProviderValidation> = z.object({
  outcome: z.enum([
    "valid",
    "invalid_key",
    "no_credit",
    "unreachable",
    "restricted",
  ]),
  message: z.string().optional(),
});
export const OperationResult: z.ZodType<OperationResult> = z.object({
  success: z.boolean(),
  error: z.string().optional(),
  validation: ProviderValidation.optional(),
});
export const ReAuthRequest = z.object({ password: z.string().min(1).max(72) });
export const ReAuthResponse = z.object({
  verified: z.boolean(),
  token: z.string(),
  expires_in: z.number().int(),
});
export const IntegrationProvider: z.ZodType<IntegrationProvider> = z.object({
  id: z.enum([
    "brave",
    "tavily",
    "perplexity",
    "duckduckgo",
    "glm",
    "baidu",
    "exa",
    "elevenlabs",
    "groq",
    "audio-model",
  ]),
  kind: z.enum(["search", "voice"]),
  display_name: z.string(),
  configured: z.boolean(),
  requires_key: z.boolean(),
  search_depth_cap: z.string().optional(),
  active: z.boolean().optional(),
  usable: z.boolean().optional(),
  fallback: z.boolean().optional(),
  fallback_automatic: z.boolean().optional(),
});
export const IntegrationProvidersResponse: z.ZodType<IntegrationProvidersResponse> =
  z.object({
    search: z.array(IntegrationProvider),
    voice: z.array(IntegrationProvider),
    active_search: z.string().optional(),
    active_voice: z.string().optional(),
    default_search: z.string().optional(),
    fallback_search: z.string().nullish(),
    fallback_ignored_reason: z.string().optional(),
    native_search_in_effect: z.boolean().optional(),
  });
export const IntegrationProviderUpdateRequest = z.object({
  kind: z.enum(["search", "voice"]),
  api_key: z.string().optional(),
  clear_api_key: z.boolean().optional(),
  active: z.boolean().optional(),
  fallback: z.boolean().optional(),
}).strict();
export const SearchProviderCheckRequest = z.object({}).partial().strict();
export const SearchProviderCheckResponse = z.object({
  provider_id: z.enum(["brave", "tavily", "perplexity", "glm", "baidu", "exa"]),
  status: z.enum([
    "success",
    "auth_error",
    "rate_limited",
    "timeout",
    "network_error",
    "provider_error",
    "invalid_response",
  ]),
  checked_at: z.string().datetime({ offset: true }),
  retry_after_seconds: z.number().int().gte(1).optional(),
}).strict();
export const TranscribeResponse = z.object({
  text: z.string(),
  language: z.string().optional(),
  duration: z.number().optional(),
});
export const VoiceProvider = z
  .object({
    provider: z.string().nullable(),
    voices: z.array(z.string()).optional(),
    voices_endpoint: z.string().nullish(),
  })
  .passthrough();
export const OnboardingProviderApiKey =
  z.object({
    auth_method: z.literal("api_key"),
    id: z.string().min(1).max(64),
    api_key: z.string().min(1),
    model: z.string().min(1).max(256).optional(),
    reasoning_effort: z.string().max(32).optional(),
    endpoint: z.string().optional(),
    protocol: z.enum(["openai-compatible", "anthropic"]).optional(),
    region: z.string().max(128).optional(),
  }) satisfies z.ZodType<OnboardingProviderApiKey>;
export const OnboardingProviderSignIn =
  z.object({
    auth_method: z.literal("sign_in"),
    id: z.string().min(1).max(64),
    model: z.string().min(1).max(256).optional(),
    reasoning_effort: z.string().max(32).optional(),
    endpoint: z.string().optional(),
  }) satisfies z.ZodType<OnboardingProviderSignIn>;
export const OnboardingPreferences: z.ZodType<OnboardingPreferences> = z.object(
  {
    name: z.string().max(200),
    tone: z.enum(["direct", "warm", "formal"]),
    detail: z.enum(["brief", "thorough"]),
  }
);
export const OnboardingCompleteRequest =
  z.object({
    provider: z.discriminatedUnion("auth_method", [
      OnboardingProviderApiKey,
      OnboardingProviderSignIn,
    ]),
    admin: z
      .object({
        username: z
          .string()
          .min(2)
          .max(63)
          .regex(/^[A-Za-z0-9][A-Za-z0-9._-]{1,62}$/),
        password: z.string().min(8),
      })
      .optional(),
    preferences: OnboardingPreferences.optional(),
  }) satisfies z.ZodType<OnboardingCompleteRequest>;
export const OnboardingCompleteResponse = z.object({
  username: z.string(),
  warning: z.string().optional(),
});
export const ProbeProviderRequest = z.object({
  id: z.string().min(1).max(64),
  auth: z.enum(["api_key", "sign_in"]),
  api_key: z.string().min(1).optional(),
  model: z.string().min(1).max(256).optional(),
  api_base: z.string().max(2048).optional(),
  region: z.string().max(128).optional(),
  protocol: z.enum(["openai-compatible", "anthropic"]).optional(),
});
export const ProbeProviderResponse: z.ZodType<ProbeProviderResponse> = z
  .object({
    success: z.boolean(),
    models: z.array(z.string()).optional(),
    probed_model: z.string().max(256).optional(),
    error: z.string().optional(),
    validation: ProviderValidation.optional(),
  })
  .passthrough();
export const ModelTokens: z.ZodType<ModelTokens> = z
  .object({
    in: z.number().int().gte(0).optional(),
    out: z.number().int().gte(0).optional(),
    cache_read: z.number().int().gte(0).optional(),
    cache_write: z.number().int().gte(0).optional(),
    cache_hit_ratio: z.number().gte(0).lte(1).nullish(),
    reasoning: z.number().int().gte(0).optional(),
    pictures: z.number().int().gte(0).optional(),
    total: z.number().int().gte(0),
  })
  .passthrough();
export const SessionStats: z.ZodType<SessionStats> = z
  .object({
    tokens_in: z.number().int().gte(0),
    tokens_out: z.number().int().gte(0),
    tokens_total: z.number().int().gte(0),
    cost: z.number().gte(0),
    tool_calls: z.number().int().gte(0),
    message_count: z.number().int().gte(0),
    tokens_cache_read: z.number().int().gte(0).optional(),
    tokens_cache_write: z.number().int().gte(0).optional(),
    by_model: z.record(ModelTokens).optional(),
    by_provider: z.record(ModelTokens).optional(),
    unpriced_tokens: z.number().int().gte(0).optional(),
    subscription_tokens: z.number().int().gte(0).optional(),
  })
  .passthrough();
export const Session: z.ZodType<Session> = z.object({
  id: z.string(),
  type: z.enum([
    "chat",
    "task",
    "channel",
    "scheduled",
    "main",
    "verifier",
    "delegate",
  ]),
  protected: z.boolean().optional(),
  needs_attention: z.boolean().optional(),
  agent_id: z.string(),
  title: z.string(),
  status: z.enum(["active", "archived", "failed", "interrupted"]),
  lifecycle_state: z
    .enum([
      "working",
      "waiting_for_answer",
      "done",
      "failed",
      "stopped",
      "interrupted",
    ])
    .optional(),
  stop_note: z
    .object({
      at: z.string().datetime({ offset: true }),
      by: z.string(),
      seq: z.number().int().gte(0),
      cause: z.enum([
        "stop",
        "redirect_pause",
        "cascade",
        "restart",
        "timeout",
      ]),
      boot_seq: z.number().int().gte(1).optional(),
    })
    .optional(),
  execution: z.enum(["queued", "running"]).optional(),
  background_command_count: z.number().int().gte(0).optional(),
  created_at: z.string().datetime({ offset: true }),
  updated_at: z.string().datetime({ offset: true }),
  model: z.string().optional(),
  provider: z.string().optional(),
  stats: SessionStats,
  workspace_id: z.string().optional(),
  task_id: z.string().optional(),
  channel: z.string(),
  partitions: z.array(z.string()).max(3650),
  last_compaction_summary: z.string().optional(),
  agent_ids: z.array(z.string()).optional(),
  compaction_summaries: z.record(z.string()).optional(),
  parent_session_id: z.string().optional(),
  child_count: z.number().int().gte(0).optional(),
});
export const SessionPage: z.ZodType<SessionPage> = z.object({
  sessions: z.array(Session),
  next_cursor: z.string().optional(),
  partial_errors: z.array(z.string()).optional(),
});
export const SessionCreateRequest = z.object({
  agent_id: z.string().min(1),
  type: z.enum(["chat", "task", "channel"]).optional(),
  workspace_id: z.string().max(128).optional(),
  new_chat_key: z
    .string()
    .min(16)
    .max(128)
    .regex(/^[A-Za-z0-9_-]+$/)
    .optional(),
});
export const Attachment: z.ZodType<Attachment> = z.object({
  type: z.enum(["image", "audio", "video", "file"]),
  path: z.string(),
  size: z.number().int(),
  mime_type: z.string(),
});
export const ToolCall: z.ZodType<ToolCall> = z.object({
  id: z.string(),
  tool: z.string(),
  status: z.enum([
    "success",
    "error",
    "pending",
    "denied",
    "running",
    "cancelled",
    "interrupted",
    "parked",
  ]),
  duration_ms: z.number().int().gte(0).optional(),
  error: z.string().optional(),
  parameters: z.object({}).partial().passthrough().optional(),
  result: z.object({}).partial().passthrough().optional(),
  parent_tool_call_id: z.string().optional(),
  content_state: z
    .enum(["full", "capped", "emptied"])
    .optional()
    .default("full"),
  media: z
    .array(
      z.object({
        type: z.enum(["image", "audio", "video", "file"]),
        url: z.string().min(1),
        filename: z.string().min(1),
        content_type: z.string().min(1),
        caption: z.string().optional(),
        page_number: z.number().int().gte(1).optional(),
        library_ref: z
          .object({ workspace_id: z.string().min(1), path: z.string().min(1) })
          .optional(),
      })
    )
    .min(1)
    .optional(),
});
export const participant: z.ZodType<participant> = z.object({
  kind: z.enum(["human", "agent"]),
  display_name: z.string().min(1).max(128),
  source: z
    .string()
    .regex(/^[a-z][a-z0-9_-]{0,31}$/)
    .optional(),
  agent: z
    .object({
      workspace_id: z.string().min(1).max(128),
      agent_id: z.string().min(1).max(128),
    })
    .optional(),
});
export const CriterionVerdict: z.ZodType<CriterionVerdict> = z.object({
  criterion_id: z.string().min(1),
  met: z.boolean(),
  reason: z.string(),
  evidence_quote: z.string().max(500).optional(),
  evidence_source: z
    .enum(["diff", "transcript", "machine_check", "file_read", "session_read"])
    .optional(),
  evidence_target: z.string().optional(),
  provenance: z
    .enum([
      "judge_read",
      "deterministic_check",
      "diff",
      "transcript",
      "session_read",
      "none",
    ])
    .optional(),
  evidence: z
    .array(
      z.object({
        part: z.string().max(1000),
        source: z.string().optional(),
        target: z.string().optional(),
        quote: z.string().max(500),
      })
    )
    .max(50)
    .optional(),
});
export const JudgeVerdict: z.ZodType<JudgeVerdict> = z.object({
  id: z.string(),
  scope: z.enum(["task", "plan", "goal"]),
  task_id: z.string().optional(),
  plan_id: z.string().optional(),
  round: z.number().int().gte(1),
  met: z.boolean(),
  per_criterion: z.array(CriterionVerdict),
  model: z.string(),
  judged_at: z.string().datetime({ offset: true }),
  judge_agent_id: z.string(),
});
export const ContextWindowNotice: z.ZodType<ContextWindowNotice> = z.object({
  kind: z.enum(["provider_retry", "mid_turn"]),
  message: z.string().min(1).max(2048),
});
export const GoalOutcome: z.ZodType<GoalOutcome> = z.object({
  goal_id: z.string().min(1),
  goal_text: z.string().min(1),
  ending: z.enum(["met", "rounds_exhausted", "stopped_by_user", "other"]),
  rounds_used: z.number().int().gte(0),
  max_rounds: z.number().int().gte(1),
  judge_reason: z.string().min(1).optional(),
  criteria_total: z.number().int().gte(1).optional(),
  ended_at: z.string().datetime({ offset: true }),
});
export const HelperEvent: z.ZodType<HelperEvent> = z.object({
  helper_session_id: z.string().min(1),
  helper_title: z.string().min(1).optional(),
  kind: z.enum([
    "verdict_unmet",
    "not_verified",
    "stopped",
    "restarted",
    "resume_refused",
    "timed_out",
    "finished",
    "question",
    "blocker",
    "failed",
  ]),
  text: z.string().min(1),
  goal_id: z.string().min(1).optional(),
  created_at: z.string().datetime({ offset: true }),
});
export const history_origin: z.ZodType<history_origin> = z.object({
  position: z
    .string()
    .min(47)
    .max(47)
    .regex(/^hp1_[A-Za-z0-9_-]{43}$/),
  entry_id: z.string().min(1).optional(),
  turn_id: z.string().min(1).optional(),
  timestamp: z.string().datetime({ offset: true }).optional(),
});
export const Message: z.ZodType<Message> = z.object({
  id: z.string(),
  history_position: z
    .string()
    .min(47)
    .max(47)
    .regex(/^hp1_[A-Za-z0-9_-]{43}$/)
    .optional(),
  client_message_id: z.string().min(1).max(128).optional(),
  input_disposition: z
    .object({
      message_id: z.string().min(1).max(255),
      client_message_id: z.string().min(1).max(128).optional(),
      state: z.literal("discarded"),
      reason: z.literal("stopped_before_delivery"),
    })
    .optional(),
  type: z
    .enum([
      "message",
      "compaction",
      "system",
      "tool_call",
      "turn_canceled",
      "judge_verdict",
      "context_window_notice",
      "provider_fallback",
    ])
    .optional(),
  view_membership: z.enum(["chat", "model", "both"]).optional(),
  role: z.enum(["user", "assistant", "system"]).optional(),
  content: z.string().optional(),
  content_original_size_bytes: z.number().int().gte(65537).optional(),
  summary: z.string().optional(),
  timestamp: z.string().datetime({ offset: true }),
  tokens: z.number().int().gte(0).optional(),
  cost: z.number().gte(0).optional(),
  status: z.enum(["ok", "error", "interrupted"]).optional(),
  attachments: z.array(Attachment).optional(),
  tool_calls: z.array(ToolCall).optional(),
  agent_id: z.string(),
  participant: z
    .object({
      kind: z.enum(["human", "agent"]),
      display_name: z.string().min(1).max(128),
      source: z
        .string()
        .regex(/^[a-z][a-z0-9_-]{0,31}$/)
        .optional(),
      agent: z
        .object({
          workspace_id: z.string().min(1).max(128),
          agent_id: z.string().min(1).max(128),
        })
        .optional(),
    })
    .optional(),
  reply_to_participant: participant.optional(),
  reply_to_message_id: z.string().min(1).optional(),
  messages_compacted: z.number().int().optional(),
  truncated: z.boolean().optional(),
  truncation_reason: z.enum(["cancelled", "max_output_tokens"]).optional(),
  turn_id: z.string().optional(),
  goal_id: z.string().optional(),
  canceled_by_user: z.string().optional(),
  canceled_by_channel: z.string().optional(),
  cancel_method: z.enum(["graceful", "hard"]).optional(),
  descendants_canceled: z.array(z.string()).optional(),
  model: z.string().optional(),
  unavailable_model: z.string().min(1).max(256).optional(),
  unavailable_code: z.enum(["rate_limited", "model_retired"]).optional(),
  provider_says: z.string().min(1).max(2000).optional(),
  failure_class: z.enum(["network", "api"]).optional(),
  verdict: JudgeVerdict.optional(),
  context_window_notice: ContextWindowNotice.optional(),
  system_subtype: z
    .enum([
      "browser_handover_notice",
      "expiry_notice",
      "goal_outcome",
      "helper_event",
      "subagent_start",
      "subagent_state",
      "subagent_message",
      "subagent_end",
      "system_line",
    ])
    .optional(),
  goal_outcome: GoalOutcome.optional(),
  system_line: z
    .object({
      line_id: z.string().min(1).max(128),
      line_type: z.enum(["info", "warning", "error", "resolved", "needs_you"]),
      text: z.string().min(1).max(4096),
      min_level: z.enum(["normal", "verbose"]),
      created_at: z.string().datetime({ offset: true }),
    })
    .optional(),
  helper_event: HelperEvent.optional(),
  subagent_start: z
    .object({
      history_origin: history_origin.optional(),
      type: z.literal("subagent_start"),
      session_id: z.string().min(1),
      span_id: z.string().min(1),
      parent_call_id: z.string().min(1),
      task_label: z.string().min(1).max(100),
      agent_id: z.string().optional(),
      child_session_id: z.string().min(1).optional(),
      seq: z.number().int().gte(1).optional(),
    })
    .optional(),
  subagent_state: z
    .object({
      history_origin: history_origin.optional(),
      type: z.literal("subagent_state"),
      session_id: z.string().min(1),
      child_session_id: z.string().min(1).optional(),
      span_id: z.string().min(1),
      state: z.enum([
        "queued",
        "running",
        "needs_input",
        "stopped",
        "completed",
        "failed",
      ]),
      control_receipt: z
        .object({
          seq: z.number().int().gte(0),
          control_id: z.string().min(1),
          verb: z.enum([
            "steer",
            "stop",
            "stop_all",
            "redirect",
            "resume",
            "respond",
            "clear_goal",
          ]),
          state: z.enum(["queued", "delivered", "applied", "superseded"]),
          accepted_at: z.string().datetime({ offset: true }),
          delivered_at: z.string().datetime({ offset: true }).optional(),
          applied_at: z.string().datetime({ offset: true }).optional(),
          superseded_at: z.string().datetime({ offset: true }).optional(),
          superseded_by_seq: z.number().int().gte(0).optional(),
          reason: z.string().optional(),
          released_control_ids: z.array(z.string()).optional(),
        })
        .optional(),
      created_at: z.string().datetime({ offset: true }),
      seq: z.number().int().gte(1).optional(),
    })
    .optional(),
  subagent_message: z
    .object({
      history_origin: history_origin.optional(),
      type: z.literal("subagent_message"),
      session_id: z.string().min(1),
      child_session_id: z.string().min(1).optional(),
      span_id: z.string().min(1),
      message_id: z.string().min(1),
      kind: z.enum([
        "progress",
        "checkpoint",
        "artifact",
        "blocker",
        "question",
        "error",
        "handback",
        "steer",
        "respond",
        "goal_status",
        "not_delivered",
      ]),
      text: z.string().optional(),
      pct: z.number().int().gte(0).lte(100).optional(),
      correlation_id: z.string().optional(),
      sender_identity: z.string().min(1),
      untrusted_origin: z.boolean(),
      created_at: z.string().datetime({ offset: true }),
      seq: z.number().int().gte(1).optional(),
    })
    .optional(),
  subagent_end: z
    .object({
      history_origin: z
        .object({
          position: z
            .string()
            .min(47)
            .max(47)
            .regex(/^hp1_[A-Za-z0-9_-]{43}$/),
          entry_id: z.string().min(1).optional(),
          turn_id: z.string().min(1).optional(),
          timestamp: z.string().datetime({ offset: true }).optional(),
        })
        .optional(),
      type: z.literal("subagent_end"),
      session_id: z.string().min(1),
      span_id: z.string().min(1),
      status: z.enum([
        "success",
        "error",
        "cancelled",
        "interrupted",
        "timeout",
        "parked",
      ]),
      duration_ms: z.number().int().gte(0).optional(),
      final_result: z.string().optional(),
      reason: z
        .enum([
          "parent_timeout",
          "parent_cancelled",
          "parent_done_early",
          "unknown",
        ])
        .optional(),
      agent_id: z.string().optional(),
      parent_call_id: z.string().optional(),
      message: z.string().optional(),
      seq: z.number().int().gte(1).optional(),
    })
    .optional(),
  terminal_outcome: z.boolean().optional(),
  room_ref: z
    .object({
      room_id: z.string().min(1).max(128),
      room_name: z.string().min(1).max(80),
      request_id: z.string().min(1).max(128),
      role: z.enum(["request", "answer"]),
    })
    .optional(),
  effort: z
    .object({
      chosen: z.string().max(32),
      sent: z.string().max(32),
      reason: z.enum([
        "mapped",
        "not_supported",
        "continuation",
        "rejected",
        "rejected_earlier",
        "extra_body",
      ]),
      provider: z.string(),
      model: z.string(),
    })
    .partial()
    .optional(),
  turn_reasoning_tokens: z.number().int().gte(0).optional(),
});
export const subagent_start: z.ZodType<subagent_start> = z.object({
  history_origin: history_origin.optional(),
  type: z.literal("subagent_start"),
  session_id: z.string().min(1),
  span_id: z.string().min(1),
  parent_call_id: z.string().min(1),
  task_label: z.string().min(1).max(100),
  agent_id: z.string().optional(),
  child_session_id: z.string().min(1).optional(),
  seq: z.number().int().gte(1).optional(),
});
export const subagent_state: z.ZodType<subagent_state> = z.object({
  history_origin: history_origin.optional(),
  type: z.literal("subagent_state"),
  session_id: z.string().min(1),
  child_session_id: z.string().min(1).optional(),
  span_id: z.string().min(1),
  state: z.enum([
    "queued",
    "running",
    "needs_input",
    "stopped",
    "completed",
    "failed",
  ]),
  control_receipt: z
    .object({
      seq: z.number().int().gte(0),
      control_id: z.string().min(1),
      verb: z.enum([
        "steer",
        "stop",
        "stop_all",
        "redirect",
        "resume",
        "respond",
        "clear_goal",
      ]),
      state: z.enum(["queued", "delivered", "applied", "superseded"]),
      accepted_at: z.string().datetime({ offset: true }),
      delivered_at: z.string().datetime({ offset: true }).optional(),
      applied_at: z.string().datetime({ offset: true }).optional(),
      superseded_at: z.string().datetime({ offset: true }).optional(),
      superseded_by_seq: z.number().int().gte(0).optional(),
      reason: z.string().optional(),
      released_control_ids: z.array(z.string()).optional(),
    })
    .optional(),
  created_at: z.string().datetime({ offset: true }),
  seq: z.number().int().gte(1).optional(),
});
export const subagent_message: z.ZodType<subagent_message> = z.object({
  history_origin: history_origin.optional(),
  type: z.literal("subagent_message"),
  session_id: z.string().min(1),
  child_session_id: z.string().min(1).optional(),
  span_id: z.string().min(1),
  message_id: z.string().min(1),
  kind: z.enum([
    "progress",
    "checkpoint",
    "artifact",
    "blocker",
    "question",
    "error",
    "handback",
    "steer",
    "respond",
    "goal_status",
    "not_delivered",
  ]),
  text: z.string().optional(),
  pct: z.number().int().gte(0).lte(100).optional(),
  correlation_id: z.string().optional(),
  sender_identity: z.string().min(1),
  untrusted_origin: z.boolean(),
  created_at: z.string().datetime({ offset: true }),
  seq: z.number().int().gte(1).optional(),
});
export const subagent_end: z.ZodType<subagent_end> = z.object({
  history_origin: z
    .object({
      position: z
        .string()
        .min(47)
        .max(47)
        .regex(/^hp1_[A-Za-z0-9_-]{43}$/),
      entry_id: z.string().min(1).optional(),
      turn_id: z.string().min(1).optional(),
      timestamp: z.string().datetime({ offset: true }).optional(),
    })
    .optional(),
  type: z.literal("subagent_end"),
  session_id: z.string().min(1),
  span_id: z.string().min(1),
  status: z.enum([
    "success",
    "error",
    "cancelled",
    "interrupted",
    "timeout",
    "parked",
  ]),
  duration_ms: z.number().int().gte(0).optional(),
  final_result: z.string().optional(),
  reason: z
    .enum([
      "parent_timeout",
      "parent_cancelled",
      "parent_done_early",
      "unknown",
    ])
    .optional(),
  agent_id: z.string().optional(),
  parent_call_id: z.string().optional(),
  message: z.string().optional(),
  seq: z.number().int().gte(1).optional(),
});
export const SessionDetail: z.ZodType<SessionDetail> = z.object({
  session: Session,
  history_state: z.object({
    status: z.enum(["available", "unavailable"]),
    reason: z
      .enum([
        "index_missing",
        "index_inconsistent",
        "catchup_limit",
        "storage_error",
        "projection_error",
      ])
      .optional(),
    message: z.string().min(1).optional(),
  }),
  messages: z.array(Message).max(100).optional(),
  page_info: z
    .object({
      mode: z.enum(["latest", "older", "newer", "window_refresh"]),
      limit: z.number().int().gte(20).lte(100),
      min_rows: z.number().int().gte(1).lte(100),
      row_count: z.number().int().gte(0),
      source_group_count: z.number().int().gte(0).lte(100),
      soft_byte_budget: z.number().int().gte(1),
      byte_ceiling: z.number().int().gte(1),
      projected_bytes: z.number().int().gte(0),
      byte_budget_exceeded: z.boolean(),
      stop_reason: z.enum([
        "row_target",
        "source_cap",
        "clear",
        "end",
        "range_end",
        "byte_budget",
        "byte_ceiling",
      ]),
      budget_override: z.enum(["height_floor", "atomic_group"]).optional(),
      first_position: z
        .string()
        .min(47)
        .max(47)
        .regex(/^hp1_[A-Za-z0-9_-]{43}$/)
        .optional(),
      last_position: z
        .string()
        .min(47)
        .max(47)
        .regex(/^hp1_[A-Za-z0-9_-]{43}$/)
        .optional(),
      stopped_at_clear: z.boolean().optional(),
      latest_clear: z
        .object({
          entry_id: z.string().min(1),
          history_position: z
            .string()
            .min(47)
            .max(47)
            .regex(/^hp1_[A-Za-z0-9_-]{43}$/),
        })
        .optional(),
      retention_generation: z.string().min(1),
      context: z.object({
        spans: z.array(
          z.object({
            span_id: z.string().min(1),
            start: subagent_start.optional(),
            state: subagent_state.optional(),
            message: subagent_message.optional(),
            end: subagent_end.optional(),
            has_run: z.boolean().optional(),
          })
        ),
        duplicate_ids: z.array(
          z.object({
            kind: z.enum(["message", "tool"]),
            id: z.string().min(1),
            canonical_position: z
              .string()
              .min(47)
              .max(47)
              .regex(/^hp1_[A-Za-z0-9_-]{43}$/),
            occurrence_count: z.number().int().gte(2),
          })
        ),
      }),
    })
    .optional(),
  has_earlier: z.boolean().optional(),
  has_later: z.boolean().optional(),
  next_before: z
    .string()
    .min(47)
    .max(47)
    .regex(/^hp1_[A-Za-z0-9_-]{43}$/)
    .optional(),
  next_after: z
    .string()
    .min(47)
    .max(47)
    .regex(/^hp1_[A-Za-z0-9_-]{43}$/)
    .optional(),
  agent_removed: z.boolean().optional(),
});
export const SessionRenameRequest = z.object({
  title: z.string().min(1).max(256),
});
export const page_info: z.ZodType<page_info> = z.object({
  mode: z.enum(["latest", "older", "newer", "window_refresh"]),
  limit: z.number().int().gte(20).lte(100),
  min_rows: z.number().int().gte(1).lte(100),
  row_count: z.number().int().gte(0),
  source_group_count: z.number().int().gte(0).lte(100),
  soft_byte_budget: z.number().int().gte(1),
  byte_ceiling: z.number().int().gte(1),
  projected_bytes: z.number().int().gte(0),
  byte_budget_exceeded: z.boolean(),
  stop_reason: z.enum([
    "row_target",
    "source_cap",
    "clear",
    "end",
    "range_end",
    "byte_budget",
    "byte_ceiling",
  ]),
  budget_override: z.enum(["height_floor", "atomic_group"]).optional(),
  first_position: z
    .string()
    .min(47)
    .max(47)
    .regex(/^hp1_[A-Za-z0-9_-]{43}$/)
    .optional(),
  last_position: z
    .string()
    .min(47)
    .max(47)
    .regex(/^hp1_[A-Za-z0-9_-]{43}$/)
    .optional(),
  stopped_at_clear: z.boolean().optional(),
  latest_clear: z
    .object({
      entry_id: z.string().min(1),
      history_position: z
        .string()
        .min(47)
        .max(47)
        .regex(/^hp1_[A-Za-z0-9_-]{43}$/),
    })
    .optional(),
  retention_generation: z.string().min(1),
  context: z.object({
    spans: z.array(
      z.object({
        span_id: z.string().min(1),
        start: subagent_start.optional(),
        state: subagent_state.optional(),
        message: subagent_message.optional(),
        end: subagent_end.optional(),
        has_run: z.boolean().optional(),
      })
    ),
    duplicate_ids: z.array(
      z.object({
        kind: z.enum(["message", "tool"]),
        id: z.string().min(1),
        canonical_position: z
          .string()
          .min(47)
          .max(47)
          .regex(/^hp1_[A-Za-z0-9_-]{43}$/),
        occurrence_count: z.number().int().gte(2),
      })
    ),
  }),
});
export const SessionHistoryResponse: z.ZodType<SessionHistoryResponse> =
  z.object({
    session_id: z.string().min(1).max(255),
    session_tokens_total: z.number().int().gte(0).optional(),
    entries: z.array(Message).max(100),
    has_earlier: z.boolean(),
    has_later: z.boolean(),
    next_before: z
      .string()
      .min(47)
      .max(47)
      .regex(/^hp1_[A-Za-z0-9_-]{43}$/)
      .optional(),
    next_after: z
      .string()
      .min(47)
      .max(47)
      .regex(/^hp1_[A-Za-z0-9_-]{43}$/)
      .optional(),
    page_info: page_info,
  });
export const PreviewRetryResponse = z.object({ status: z.literal("started") });
export const ConfigurationRevision = z.string();
export const ConfigurationPersistenceStatus = z.enum([
  "complete",
  "partial",
  "none",
]);
export const ConfigurationActivationStatus = z.enum([
  "active",
  "failed",
  "not_attempted",
]);
export const AgentFieldDescriptor: z.ZodType<AgentFieldDescriptor> = z.object({
  name: z.string(),
  editable: z.boolean(),
  reason: z.string().optional(),
});
export const AgentFigure = z.enum([
  "Robot",
  "Man",
  "Woman",
  "Omnipus",
  "Monogram",
]);
export const AgentRole = z.enum([
  "writer",
  "designer",
  "image",
  "video",
  "audio",
  "social",
  "developer",
  "data",
  "analyst",
  "itops",
  "automation",
  "security",
  "quality",
  "science",
  "orchestrator",
  "project",
  "product",
  "sales",
  "marketing",
  "finance",
  "legal",
  "support",
  "documents",
  "researcher",
  "people",
  "tutor",
  "knowledge",
  "translator",
  "general",
  "personal",
  "office",
]);
export const AgentColor = z.enum([
  "#6E8BA8",
  "#7A8C9E",
  "#4F8A80",
  "#5E6973",
  "#7B7290",
  "#B76E79",
  "#A97142",
  "#9C8A5B",
  "#CDBA96",
  "#8E9196",
]);
export const MaxToolIterationsSource = z.enum(["global", "agent"]);
export const AgentToolsMcpServerBinding: z.ZodType<AgentToolsMcpServerBinding> =
  z
    .object({ id: z.string(), tools: z.array(z.string()).optional() })
    .passthrough();
export const ToolPolicy = z.enum(["allow", "ask", "deny"]);
export const AgentSkillsCfg: z.ZodType<AgentSkillsCfg> = z.object({
  policies: z.record(ToolPolicy),
});
export const AgentToolsCfg: z.ZodType<AgentToolsCfg> = z
  .object({
    builtin: z
      .object({ policies: z.record(z.enum(["allow", "ask", "deny"])) })
      .passthrough(),
    mcp: z
      .object({ servers: z.array(AgentToolsMcpServerBinding) })
      .partial()
      .passthrough(),
    skills: AgentSkillsCfg,
  })
  .partial()
  .passthrough();
export const FallbackModel: z.ZodType<FallbackModel> = z.object({
  model: z.string().max(256),
  provider: z.string().max(64).optional(),
  reasoning_effort: z.string().max(32).optional(),
}).strict();
export const AgentModelParams: z.ZodType<AgentModelParams> = z
  .object({
    temperature: z.number().gte(0).lte(2),
    max_tokens: z.number().int().gte(1),
  })
  .partial()
  .passthrough();
export const AgentStats: z.ZodType<AgentStats> = z
  .object({
    total_sessions: z.number().int().gte(0),
    total_tokens: z.number().int().gte(0),
    total_cost: z.number().gte(0),
    last_active: z.string().datetime({ offset: true }).optional(),
  })
  .passthrough();
export const ExternalCliTool = z.enum(["claude-code", "codex", "opencode"]);
export const ExecutorConfig: z.ZodType<ExecutorConfig> = z
  .object({
    kind: z.enum(["native", "external-cli", "remote-a2a"]),
    cli: ExternalCliTool,
    effective_cli_path: z.string(),
    effective_preset_args: z.string(),
    program_warning: z.string(),
    env_overrides: z.record(z.string()),
    cli_args: z.string(),
  })
  .partial();
export const ContextWindowSource = z.enum([
  "operator",
  "live",
  "catalog",
  "floor",
]);
export const Agent: z.ZodType<Agent> = z
  .object({
    programs: z.array(z.string().min(1).max(64)).max(32).optional(),
    revision: ConfigurationRevision.regex(/^[a-f0-9]{64}$/),
    persistence_status: ConfigurationPersistenceStatus.optional(),
    activation_status: ConfigurationActivationStatus.optional(),
    changed_fields: z.array(z.string()).optional(),
    error_stage: z.string().optional(),
    message: z.string().optional(),
    editable_fields: z.array(AgentFieldDescriptor).optional(),
    id: z.string(),
    name: z.string().min(1).max(100),
    type: z.enum(["core", "system", "Main", "Subagent", "subagent_3p"]),
    locked: z.boolean(),
    figure: AgentFigure,
    role: AgentRole,
    color: AgentColor.optional(),
    model: z.string().max(256).optional(),
    provider: z.string().max(64).optional(),
    reasoning_effort: z.string().max(32).optional(),
    description: z.string().optional(),
    status: z.enum(["active", "idle", "draft", "error"]),
    soul: z.string(),
    warning: z.string().optional(),
    max_tool_iterations: z.number().int().gte(1).lte(1000),
    max_tool_iterations_source: MaxToolIterationsSource,
    max_tool_iterations_override: z.number().int().gte(1).optional(),
    max_tool_iterations_override_ignored: z.boolean(),
    tools_cfg: AgentToolsCfg.optional(),
    fallback_models: z.array(FallbackModel).max(2).optional(),
    model_params: AgentModelParams.optional(),
    stats: AgentStats.optional(),
    skill_grants: z.record(z.string()).optional(),
    skills: z.array(z.string()).optional(),
    stale_skill_grants: z.array(z.string()).optional(),
    updated_at: z.string().datetime({ offset: true }).optional(),
    voice: z.string().nullish(),
    executor: ExecutorConfig.optional(),
    degraded_reason: z.literal("needs_provider").optional(),
    needs_model: z.boolean(),
    context_window_effective: z.number().int().gte(0).optional(),
    full_skills_tokens: z.number().int().gte(0).optional(),
    context_window_source: ContextWindowSource.optional(),
    context_window_clamped: z.boolean().optional(),
    context_window_override: z.number().int().gte(1).optional(),
    memory_enabled: z.boolean().optional().default(true),
  })
  .passthrough();
export const AgentMCPBinding: z.ZodType<AgentMCPBinding> = z.object({
  id: z.string().min(1),
  tools: z.array(z.string().min(1)).optional(),
});
export const ToolPolicyChanges: z.ZodType<ToolPolicyChanges> = z
  .object({
    set: z.record(z.enum(["allow", "ask", "deny"])),
    remove: z.array(z.string().min(1)),
  })
  .partial();
export const AgentCreateRequestMain =
  z.object({
    mcp_servers: z.array(AgentMCPBinding).optional(),
    tool_policy_changes: ToolPolicyChanges.optional(),
    type: z.literal("Main"),
    name: z.string().min(1).max(100),
    description: z.string().optional(),
    model: z.string().optional(),
    provider: z.string().max(64).optional(),
    reasoning_effort: z.string().max(32).optional(),
    figure: AgentFigure.optional(),
    role: AgentRole.optional(),
    color: AgentColor.optional(),
    tools_cfg: AgentToolsCfg.optional(),
    fallback_models: z.array(FallbackModel).max(2).optional(),
    model_params: z
      .object({ temperature: z.number(), max_tokens: z.number().int() })
      .partial()
      .passthrough()
      .optional(),
    skills: z.array(z.string()).optional(),
    soul: z.string().min(1),
    voice: z.string().nullish(),
    max_tool_iterations: z.number().int().gte(1).lte(1000).optional(),
  }).strict() satisfies z.ZodType<AgentCreateRequestMain>;
export const AgentCreateRequestSubagent =
  z.object({
    mcp_servers: z.array(AgentMCPBinding).optional(),
    tool_policy_changes: ToolPolicyChanges.optional(),
    type: z.literal("Subagent"),
    name: z.string().min(1).max(100),
    description: z.string().optional(),
    model: z.string().optional(),
    provider: z.string().max(64).optional(),
    reasoning_effort: z.string().max(32).optional(),
    figure: AgentFigure.optional(),
    role: AgentRole.optional(),
    color: AgentColor.optional(),
    tools_cfg: AgentToolsCfg.optional(),
    fallback_models: z.array(FallbackModel).max(2).optional(),
    model_params: z
      .object({ temperature: z.number(), max_tokens: z.number().int() })
      .partial()
      .passthrough()
      .optional(),
    skills: z.array(z.string()).optional(),
    soul: z.string().min(1),
    max_tool_iterations: z.number().int().gte(1).lte(1000).optional(),
  }).strict() satisfies z.ZodType<AgentCreateRequestSubagent>;
export const ExecutorConfigCreate: z.ZodType<ExecutorConfigCreate> = z.object({
  cli: ExternalCliTool,
  env_overrides: z.record(z.string()).optional(),
  cli_args: z.string().optional(),
});
export const AgentCreateRequestSubagent3p =
  z.object({
    type: z.literal("subagent_3p"),
    name: z.string().min(1).max(100),
    description: z.string().optional(),
    model: z.string().optional(),
    provider: z.string().max(64).optional(),
    figure: AgentFigure.optional(),
    role: AgentRole.optional(),
    color: AgentColor.optional(),
    executor: ExecutorConfigCreate,
    max_tool_iterations: z.number().int().gte(1).lte(1000).optional(),
  }).strict() satisfies z.ZodType<AgentCreateRequestSubagent3p>;
export const AgentCreateRequest =
  z.discriminatedUnion("type", [
    AgentCreateRequestMain,
    AgentCreateRequestSubagent,
    AgentCreateRequestSubagent3p,
  ]) satisfies z.ZodType<AgentCreateRequest>;
export const FallbackModelPair: z.ZodType<FallbackModelPair> = z.object({
  model: z.string().min(1).max(256),
  provider: z.string().min(1).max(64),
  reasoning_effort: z.string().max(32).optional(),
});
export const ExecutorConfigUpdate: z.ZodType<ExecutorConfigUpdate> = z
  .object({
    env_overrides: z.record(z.string()),
    env_overrides_remove: z.array(z.string()).max(64),
    cli_args: z.string(),
  })
  .partial();
export const AgentUpdateRequest: z.ZodType<AgentUpdateRequest> = z.object({
  programs: z.array(z.string().min(1).max(64)).max(32).optional(),
  revision: ConfigurationRevision.regex(/^[a-f0-9]{64}$/),
  mcp_servers: z.array(AgentMCPBinding).optional(),
  tool_policy_changes: ToolPolicyChanges.optional(),
  name: z.string().min(1).max(100).optional(),
  description: z.string().optional(),
  model: z.string().optional(),
  provider: z.string().max(64).optional(),
  reasoning_effort: z.string().max(32).optional(),
  context_window_override: z.number().int().gte(1).nullish(),
  soul: z.string().min(1).optional(),
  max_tool_iterations: z.number().int().gte(1).lte(1000).nullish(),
  figure: AgentFigure.optional(),
  role: AgentRole.optional(),
  color: AgentColor.optional(),
  fallback_models: z.array(FallbackModelPair).max(2).optional(),
  model_params: z
    .object({ temperature: z.number(), max_tokens: z.number().int() })
    .partial()
    .passthrough()
    .optional(),
  tools_cfg: AgentToolsCfg.optional(),
  skills: z.array(z.string()).optional(),
  voice: z.string().nullish(),
  executor: ExecutorConfigUpdate.optional(),
  memory_enabled: z.boolean().optional(),
});
export const ConfigurationMutationState: z.ZodType<ConfigurationMutationState> =
  z.object({
    revision: ConfigurationRevision.regex(/^[a-f0-9]{64}$/),
    persistence_status: ConfigurationPersistenceStatus,
    activation_status: ConfigurationActivationStatus,
    changed_fields: z.array(z.string()),
    error_stage: z.string().optional(),
    message: z.string().optional(),
  });
export const AgentDependency: z.ZodType<AgentDependency> = z.object({
  workspace_id: z.string().min(1).max(128),
  kind: z.enum([
    "channel_main_agent",
    "people_row",
    "mailbox",
    "private_secret",
    "room",
  ]),
  id: z.string().min(1).max(256),
  label: z.string().min(1).max(200),
});
export const AgentDependencyList: z.ZodType<AgentDependencyList> = z.object({
  agent_id: z.string().min(1).max(128),
  dependencies: z.array(AgentDependency).max(10000),
});
export const AgentActivityRun = z.object({
  run_id: z.string().min(1),
  task_id: z.string().min(1),
  task_title: z.string(),
  kind: z.enum(["task", "scheduled"]),
  mode: z.enum(["main", "isolated"]),
  state: z.enum(["running", "queued", "waiting"]),
  role: z.enum(["assignee", "recipient"]),
  agent_id: z.string().min(1),
  session_id: z.string().optional(),
  started_at: z.string().datetime({ offset: true }),
});
export const AgentToolEntry: z.ZodType<AgentToolEntry> = z
  .object({
    name: z.string(),
    configured_policy: z.enum(["allow", "ask", "deny"]),
    effective_policy: z.enum(["allow", "ask", "deny"]),
    manifest_tier: z.enum(["full", "compressed", "infra"]),
  })
  .passthrough();
export const AgentSkillEntry: z.ZodType<AgentSkillEntry> = z.object({
  key: z.string().min(1),
  name: z.string().min(1),
  display_name: z.string(),
  granted: z.boolean(),
  project_workspace: z.string().nullable(),
  configured_policy: z.enum(["allow", "ask", "deny"]).nullable(),
  global_policy: ToolPolicy,
  effective_policy: ToolPolicy,
  unverified: z.boolean(),
});
export const AgentToolsResponse: z.ZodType<AgentToolsResponse> = z.object({
  revision: ConfigurationRevision.regex(/^[a-f0-9]{64}$/),
  persistence_status: ConfigurationPersistenceStatus.optional(),
  activation_status: ConfigurationActivationStatus.optional(),
  changed_fields: z.array(z.string()).optional(),
  error_stage: z.string().optional(),
  message: z.string().optional(),
  override_names: z.array(z.string()),
  config: AgentToolsCfg,
  tools: z.array(AgentToolEntry),
  skill_entries: z.array(AgentSkillEntry),
  agent_type: z
    .enum(["core", "system", "Main", "Subagent", "subagent_3p"])
    .optional(),
});
export const AgentToolsUpdateRequest: z.ZodType<AgentToolsUpdateRequest> =
  z.object({
    revision: ConfigurationRevision.regex(/^[a-f0-9]{64}$/),
    override_names: z.array(z.string()),
    config: AgentToolsCfg.optional(),
    builtin: z
      .object({
        policies: z.record(z.enum(["allow", "ask", "deny"])),
        mode: z.enum(["explicit", "inherit"]).optional(),
        visible: z.array(z.string()).optional(),
      })
      .passthrough()
      .optional(),
    mcp: z
      .object({ servers: z.array(AgentToolsMcpServerBinding) })
      .partial()
      .passthrough()
      .optional(),
    skills: AgentSkillsCfg.optional(),
  });
export const RunnerTestResponse = z.object({
  ok: z.boolean(),
  reason: z.enum([
    "",
    "missing-binary",
    "handshake-failed",
    "unauthenticated",
    "unknown-cli",
    "not-external-cli",
  ]),
  message: z.string(),
  cli: z.string().optional(),
  cli_version: z.string().optional(),
});
export const ExecutorDefaults: z.ZodType<ExecutorDefaults> = z.object({
  cli: ExternalCliTool,
  auto_applied_flags: z.array(z.string()),
  notes: z.string(),
});
export const ExecutorCommandPreviewRequest: z.ZodType<ExecutorCommandPreviewRequest> =
  z.object({
    cli: ExternalCliTool,
    model: z.string().max(256).optional(),
    cli_args: z.string().max(4096).optional(),
    max_tool_iterations: z.number().int().gte(1).lte(1000).optional(),
  });
export const ExecutorCommandPreviewResponse = z.object({
  binary: z.string(),
  argv: z.array(z.string()),
  command_line: z.string(),
  prompt_delivery: z.enum(["stdin", "positional argument after --"]),
  model_dropped_reason: z.string().optional(),
  dropped_args: z.array(z.object({ flag: z.string(), reason: z.string() })),
});
export const ExecutorSmokeTestRequest: z.ZodType<ExecutorSmokeTestRequest> =
  z.object({
    cli: ExternalCliTool,
    agent_id: z.string().max(128).optional(),
    model: z.string().max(256).optional(),
    cli_args: z.string().max(4096).optional(),
  });
export const ExecutorSmokeTestResponse = z.object({
  ok: z.boolean(),
  response_text: z.string().optional(),
  error: z.string().optional(),
  duration_ms: z.number().int(),
  used_agent_workspace: z.boolean(),
});
export const SessionScopeResponse = z
  .object({
    dm_scope: z.enum([
      "main",
      "per-peer",
      "per-channel-peer",
      "per-account-channel-peer",
    ]),
  })
  .passthrough();
export const SessionScopeRequest = z.object({
  dm_scope: z.enum([
    "main",
    "per-peer",
    "per-channel-peer",
    "per-account-channel-peer",
  ]),
});
export const SessionScopeUpdateResponse = z
  .object({
    saved: z.boolean(),
    requires_restart: z.boolean(),
    applied_dm_scope: z.string(),
    warning: z.string().optional(),
  })
  .passthrough();
export const HealthResponse = z.object({
  status: z.enum(["ok", "degraded"]),
  reason: z.string().optional(),
  uptime: z.string().optional(),
  pid: z.number().int().optional(),
  audit_logger: z.enum(["ok", "unavailable", "unknown"]).optional(),
  audit_skipped: z.object({}).partial().passthrough().optional(),
  audit_degraded: z.boolean().optional(),
  sandbox: z.object({}).partial().passthrough().optional(),
  catalog: z
    .object({ degraded: z.boolean(), reason: z.string().optional() })
    .optional(),
});
export const AboutResponse = z.object({
  version: z.string(),
  go_version: z.string(),
  os: z.string(),
  arch: z.string(),
  uptime: z.string(),
  uptime_seconds: z.number().int().gte(0),
  pid: z.number().int(),
  preview_enabled: z.boolean(),
  warmup_timeout_seconds: z.number().int().gte(0),
  frame_ancestors_fallback: z.boolean(),
  device_pairing_enabled: z.boolean(),
});
export const VersionResponse = z.object({
  version: z.string().regex(/^\d+\.\d+\.\d+(?:[-+].*)?$/),
  build_sha: z.string().regex(/^([0-9a-f]{7,40}|dev)$/),
});
export const ModelVisibility = z.enum([
  "hidden",
  "name_only",
  "name_and_description",
  "full",
]);
export const ToolRegistryEntry: z.ZodType<ToolRegistryEntry> = z
  .object({
    name: z.string(),
    description: z.string(),
    scope: z.enum(["core", "general"]),
    category: z.string(),
    source: z.enum(["builtin", "mcp"]),
    server_id: z.string().optional(),
    auto_approve: z.enum(["runs", "runs_if_args", "asks"]).optional(),
    visibility: ModelVisibility,
    visibility_locked: z.boolean(),
    permission_fixed: z.boolean(),
  })
  .passthrough();
export const ApprovalAllowDuration = z.enum(["1h", "3h", "1d"]);
export const ToolApprovalActionRequest: z.ZodType<ToolApprovalActionRequest> =
  z.object({
    action: z.enum([
      "deny",
      "allow_once",
      "allow_for",
      "cancel",
      "approve_version",
      "approve_version_allow_for",
    ]),
    duration: ApprovalAllowDuration.optional(),
    scope: z.enum(["exact", "prefix"]).optional(),
  });
export const ToolApprovalApplied: z.ZodType<ToolApprovalApplied> = z.object({
  call_released: z.boolean(),
  timed_allowance: z.boolean(),
  trust_approved: z.boolean(),
});
export const ToolApprovalResponse: z.ZodType<ToolApprovalResponse> = z
  .object({
    approval_id: z.string(),
    action: z.enum([
      "deny",
      "allow_once",
      "allow_for",
      "cancel",
      "approve_version",
      "approve_version_allow_for",
    ]),
    scope: z.enum(["exact", "prefix"]).optional(),
    status: z.literal("ok"),
    grant_recorded: z.boolean().optional(),
    expires_at: z.string().datetime({ offset: true }).optional(),
    applied: ToolApprovalApplied.optional(),
    not_applied_reason: z.string().min(1).max(500).optional(),
  })
  .passthrough();
export const PermissionSettings: z.ZodType<PermissionSettings> = z.object({
  policies: z.record(ToolPolicy),
  skill_policies: z.record(ToolPolicy),
  visibility: z.record(ModelVisibility),
  skill_visibility: z.record(ModelVisibility),
  skill_trust: ToolPolicy,
});
export const PermissionSettingsPatch: z.ZodType<PermissionSettingsPatch> = z
  .object({
    policies: z.record(ToolPolicy),
    skill_policies: z.record(ToolPolicy),
    visibility: z.record(ModelVisibility),
    skill_visibility: z.record(ModelVisibility),
    skill_trust: ToolPolicy,
  })
  .partial();
export const ExecProxyStatus = z
  .object({
    enabled: z.boolean(),
    running: z.boolean(),
    address: z.string().optional(),
  })
  .passthrough();
export const PromptGuardResponse = z.object({
  level: z.enum(["low", "medium", "high"]),
  requires_restart: z.boolean(),
});
export const PromptGuardUpdateRequest = z.object({
  level: z.enum(["low", "medium", "high"]),
});
export const PromptGuardUpdateResponse = z.object({
  saved: z.boolean(),
  requires_restart: z.boolean(),
  applied_level: z.enum(["low", "medium", "high"]),
  warning: z.string().optional(),
});
export const RateLimitsResponse = z
  .object({
    enabled: z.boolean(),
    max_agent_llm_calls_per_hour: z.number().int().gte(0),
    max_agent_tool_calls_per_minute: z.number().int().gte(0),
  })
  .passthrough();
export const RateLimitsUpdateRequest = z
  .object({
    max_agent_llm_calls_per_hour: z.number().int().gte(0),
    max_agent_tool_calls_per_minute: z.number().int().gte(0),
  })
  .partial();
export const RateLimitsUpdateResponse = z
  .object({
    saved: z.boolean(),
    requires_restart: z.boolean(),
    applied: z
      .object({
        max_agent_llm_calls_per_hour: z.number().int().gte(0),
        max_agent_tool_calls_per_minute: z.number().int().gte(0),
      })
      .partial()
      .passthrough()
      .optional(),
    warning: z.string().optional(),
  })
  .passthrough();
export const SandboxConfig = z
  .object({
    mode: z.enum(["off", "permissive", "enforce"]),
    filesystem_model: z.enum(["confined", "open"]),
    applied_mode: z.string(),
    allow_network_outbound: z.boolean(),
    allowed_paths: z.array(z.string()),
    ssrf_enabled: z.boolean(),
    ssrf_allow_internal: z.array(z.string()),
    ssrf: z
      .object({ enabled: z.boolean(), allow_internal: z.array(z.string()) })
      .partial()
      .passthrough(),
    god_mode: z.boolean(),
    god_mode_available: z.boolean(),
    workspace_path_guard: z.boolean(),
    workspace_path_guard_env_override: z.boolean(),
    auto_approve: z.boolean(),
    requires_restart: z.boolean(),
    saved: z.boolean(),
  })
  .partial()
  .passthrough();
export const SandboxConfigUpdate = z
  .object({
    mode: z.enum(["off", "permissive", "enforce"]),
    filesystem_model: z.enum(["confined", "open"]),
    allow_network_outbound: z.boolean(),
    allowed_paths: z.array(z.string()),
    ssrf_enabled: z.boolean(),
    ssrf_allow_internal: z.array(z.string()),
    ssrf: z
      .object({ allow_internal: z.array(z.string()) })
      .partial()
      .passthrough(),
    auto_approve: z.boolean(),
    workspace_path_guard: z.boolean(),
  })
  .partial()
  .passthrough();
export const SandboxStatus = z
  .object({
    backend: z.string(),
    available: z.boolean(),
    kernel_level: z.boolean(),
    policy_applied: z.boolean(),
    abi_version: z.number().int().optional(),
    issue_ref: z.string().optional(),
    blocked_syscalls: z.array(z.string()).optional(),
    seccomp_enabled: z.boolean(),
    landlock_features: z.array(z.string()).optional(),
    notes: z.array(z.string()).optional(),
    mode: z.string().optional(),
    filesystem_model: z.enum(["confined", "open"]).optional(),
    disabled_by: z.string().optional(),
    landlock_enforced: z.boolean().optional(),
    seccomp_enforced: z.boolean().optional(),
    audit_only: z.boolean().optional(),
    bind_ports_count: z.number().int().gte(0),
    kernel_sandbox_active: z.boolean().optional(),
    auto_approve_effective: z.boolean().optional(),
    god_mode_active: z.boolean().optional(),
  })
  .passthrough();
export const AuditEntry: z.ZodType<AuditEntry> = z
  .object({
    timestamp: z.string().datetime({ offset: true }),
    event: z.string().regex(/^[a-z_.]+$/),
    decision: z.enum(["allow", "deny", "error"]).optional(),
    agent_id: z.string().optional(),
    session_id: z.string().optional(),
    user: z.string().optional(),
    tool: z.string().optional(),
    command: z.string().optional(),
    parameters: z.object({}).partial().passthrough().optional(),
    policy_rule: z.string().optional(),
    details: z.object({}).partial().passthrough().optional(),
    fields: z.object({}).partial().passthrough().optional(),
    actor: z.string().optional(),
    resource: z.string().optional(),
    old_value: z.unknown().optional(),
    new_value: z.unknown().optional(),
  })
  .passthrough();
export const AuditLogResponse: z.ZodType<AuditLogResponse> = z.object({
  entries: z.array(AuditEntry),
  chain_status: z.enum(["valid", "broken", "unknown"]),
  chain_broken_index: z.number().int().optional(),
});
export const AuditLogToggle = z.object({ enabled: z.boolean() });
export const AuditLogToggleRequest = z.object({ enabled: z.boolean() });
export const AuditLogUpdateResponse = z.object({
  saved: z.boolean(),
  requires_restart: z.boolean(),
  applied_enabled: z.boolean(),
});
export const RetentionSweepResult = z
  .object({
    removed: z.number().int().gte(0),
    skipped_reason: z.string().optional(),
  })
  .passthrough();
export const MaxToolIterationsSavedState = z.enum([
  "ok",
  "missing",
  "below_min",
  "above_max",
]);
export const MaxToolIterationAgentChange: z.ZodType<MaxToolIterationAgentChange> =
  z.object({
    agent_id: z.string(),
    agent_name: z.string(),
    old_value: z.number().int(),
    new_value: z.number().int().gte(1).lte(1000),
  });
export const PerformancePendingApply: z.ZodType<PerformancePendingApply> =
  z.object({
    stage: z.enum(["refresh", "reload"]),
    changed_fields: z.array(
      z.enum([
        "max_parallel_agents",
        "goal_max_rounds",
        "goal_reminder_quiet_seconds",
        "goal_stalled_checkin_enabled",
        "goal_stalled_checkin_minutes",
        "max_tool_iterations",
      ])
    ),
  });
export const PerformanceSettings: z.ZodType<PerformanceSettings> = z
  .object({
    max_parallel_agents: z.number().int().gte(1),
    effective_max_parallel_agents: z.number().int().gte(1),
    max_parallel_agents_configured: z.boolean(),
    goal_max_rounds: z.number().int().gte(1),
    goal_reminder_quiet_seconds: z.number().int().gte(30).lte(3600),
    goal_stalled_checkin_enabled: z.boolean(),
    goal_stalled_checkin_minutes: z.number().int().gte(5).lte(1440),
    max_tool_iterations: z.number().int().gte(1).lte(1000),
    max_tool_iterations_saved_state: MaxToolIterationsSavedState,
    max_tool_iterations_saved_raw: z.number().int(),
    max_tool_iterations_lowered_agents: z.array(MaxToolIterationAgentChange),
    pending_apply: PerformancePendingApply,
  })
  .partial();
export const MaxToolIterationsConfirmedAgent: z.ZodType<MaxToolIterationsConfirmedAgent> =
  z.object({ agent_id: z.string(), old_value: z.number().int() });
export const PerformanceSettingsUpdate: z.ZodType<PerformanceSettingsUpdate> = z
  .object({
    max_parallel_agents: z.number().int().gte(0),
    goal_max_rounds: z.number().int().gte(1),
    goal_reminder_quiet_seconds: z.number().int().gte(30).lte(3600),
    goal_stalled_checkin_enabled: z.boolean(),
    goal_stalled_checkin_minutes: z.number().int().gte(5).lte(1440),
    max_tool_iterations: z.number().int().gte(1).lte(1000),
    confirmed_lowering: z.array(MaxToolIterationsConfirmedAgent),
  })
  .partial();
export const MaxToolIterationsLoweringPreview: z.ZodType<MaxToolIterationsLoweringPreview> =
  z.object({
    value: z.number().int().gte(1).lte(1000),
    agents: z.array(MaxToolIterationAgentChange),
  });
export const MaxToolIterationsLoweringConflict: z.ZodType<MaxToolIterationsLoweringConflict> =
  z.object({
    error: z.string(),
    code: z.string(),
    preview: MaxToolIterationsLoweringPreview,
  });
export const MemorySettings: z.ZodType<MemorySettings> = z
  .object({
    auto_recap_enabled: z.boolean(),
    idle_timeout_minutes: z.number().int().gte(1).lte(1440),
    bootstrap_recap_enabled: z.boolean(),
    bootstrap_recap_max_per_minute: z.number().int().gte(1).lte(60),
    recap_model: z.string().max(256),
    recap_fallback_models: z.array(FallbackModel),
    recap_provider: z.string().max(64),
    recap_reasoning_effort: z.string().max(32),
    recap_max_output_tokens: z.number().int().gte(512).lte(16384),
    recap_input_tokens: z.number().int().gte(500).lte(32000),
    recap_summary_words: z.number().int().gte(50).lte(500),
    recap_list_items: z.number().int().gte(1).lte(10),
    recap_fallback_context_chars: z.number().int().gte(200).lte(8000),
    recap_timeout_seconds: z.number().int().gte(15).lte(300),
    recap_stream_retries: z.number().int().gte(0).lte(5),
    recap_retry_pause_ms: z.number().int().gte(100).lte(5000),
    recap_chars_per_token: z.number().int().gte(2).lte(8),
    bootstrap_recap_min_spacing_seconds: z.number().int().gte(1).lte(60),
  })
  .partial();
export const RetentionSettings = z.object({
  session_days: z.number().int(),
  memory_retros_days: z.number().int(),
  memory_retros_forever: z.boolean(),
  keep_everything_forever: z.boolean(),
});
export const RetentionSettingsUpdate = z
  .object({
    session_days: z.number().int().gte(1).lte(365),
    memory_retros_days: z.number().int().gte(1).lte(730),
    memory_retros_forever: z.boolean(),
  })
  .partial();
export const ContextModelOverride: z.ZodType<ContextModelOverride> = z.object({
  provider: z.string().min(1).max(64),
  model: z.string().min(1).max(256),
  context_window: z.number().int().gte(1),
});
export const ContextSettings: z.ZodType<ContextSettings> = z.object({
  mcp_result_cap: z.number().int().gte(1).lte(150000),
  builtin_success_cap: z.number().int().gte(1).lte(150000),
  builtin_failure_cap: z.number().int().gte(1).lte(150000),
  tool_result_share_fraction: z.number().gt(0).lte(1),
  ingest_bound_bytes: z.number().int().gte(1).lte(8388607),
  default_context_window: z.number().int().gte(1).nullish(),
  model_overrides: z.array(ContextModelOverride),
});
export const ContextSettingsUpdate: z.ZodType<ContextSettingsUpdate> = z
  .object({
    mcp_result_cap: z.number().int().gte(1).lte(150000),
    builtin_success_cap: z.number().int().gte(1).lte(150000),
    builtin_failure_cap: z.number().int().gte(1).lte(150000),
    tool_result_share_fraction: z.number().gt(0).lte(1),
    ingest_bound_bytes: z.number().int().gte(1).lte(8388607),
    default_context_window: z.number().int().gte(1).nullable(),
    model_overrides: z.array(ContextModelOverride),
  })
  .partial();
export const CliDetectEntry: z.ZodType<CliDetectEntry> = z.object({
  installed: z.boolean(),
  path: z.string().nullish(),
  link_path: z.string().nullish(),
  source: z.enum(["path", "well-known"]).nullish(),
});
export const CliPresetView: z.ZodType<CliPresetView> = z.object({
  path: z.string(),
  preset_args: z.string(),
  detected: CliDetectEntry,
});
export const ThirdPartyAgentSettingsView: z.ZodType<ThirdPartyAgentSettingsView> =
  z.object({
    clis: z.object({
      "claude-code": CliPresetView,
      codex: CliPresetView,
      opencode: CliPresetView,
    }),
  });
export const CliPreset: z.ZodType<CliPreset> = z.object({
  path: z.string().max(4096),
  preset_args: z.string().max(4096),
});
export const ThirdPartyAgentSettings: z.ZodType<ThirdPartyAgentSettings> =
  z.object({
    clis: z
      .object({
        "claude-code": CliPreset,
        codex: CliPreset,
        opencode: CliPreset,
      })
      .partial(),
  });
export const ChannelId = z.string();
export const ChannelIdentity: z.ZodType<ChannelIdentity> = z.object({
  kind: z.enum(["agent", "user"]),
  id: z.string().optional(),
});
export const ChannelRejectedSenders: z.ZodType<ChannelRejectedSenders> =
  z.object({
    count: z.number().int().gte(1),
    recent: z.array(z.string()).max(20),
  });
export const ChannelEntry: z.ZodType<ChannelEntry> = z.object({
  id: ChannelId.regex(/^[a-z0-9-]+(\.[a-z0-9-]+)?$/),
  instance_id: z.string().optional(),
  name: z.string(),
  transport: z.enum([
    "websocket",
    "webhook",
    "bridge",
    "native",
    "tcp",
    "http",
    "serial",
    "email",
  ]),
  enabled: z.boolean(),
  description: z.string(),
  identity: ChannelIdentity.optional(),
  native_available: z.boolean().optional(),
  degraded: z.boolean().optional(),
  degraded_reason: z.string().optional(),
  last_dropped_at: z.string().datetime({ offset: true }).optional(),
  outbound_policy: z.enum(["reply_only", "agent_may_start"]).optional(),
  rejected_senders: ChannelRejectedSenders.optional(),
});
export const ChannelCreateRequest = z.object({
  type: z.string(),
  slug: z.string().regex(/^[a-z0-9-]{1,32}$/),
});
export const ChannelCreateResponse = z.object({
  id: z.string(),
  type: z.string(),
  enabled: z.boolean(),
});
export const ChannelEnableRequest = z
  .object({
    pairing_retry: z.object({
      request_id: z.string().min(1).max(128).regex(/\S/),
      session_id: z.string().min(1).max(255).regex(/\S/),
    }),
  })
  .partial();
export const ChannelEnabledResponse: z.ZodType<ChannelEnabledResponse> =
  z.object({
    id: ChannelId.regex(/^[a-z0-9-]+(\.[a-z0-9-]+)?$/),
    enabled: z.boolean(),
  });
export const ChannelConfigureResponse = z
  .object({
    apply_outcome: z.enum([
      "applied",
      "applied_not_running",
      "unconfirmed",
      "failed",
      "no_reload_needed",
    ]),
    apply_reason: z.string().optional(),
    apply_note: z.string().optional(),
  })
  .passthrough();
export const ChannelConfigureError = z.object({
  error: z.string(),
  code: z.enum([
    "could_not_save",
    "credential_saved_not_saved",
    "saved_not_refreshed",
  ]),
  detail: z.string().max(500).optional(),
});
export const ChannelOutbound: z.ZodType<ChannelOutbound> = z.object({
  policy: z.enum(["reply_only", "agent_may_start"]),
  targets: z.array(z.string().min(1).max(64)).max(20),
});
export const ChannelAvailability: z.ZodType<ChannelAvailability> = z.object({
  state: z.enum(["running", "not_running", "not_loaded"]),
  reason: z.string().max(500).optional(),
});
export const ChannelOutboundRead: z.ZodType<ChannelOutboundRead> = z.object({
  outbound: ChannelOutbound,
  revision: z.string(),
  availability: ChannelAvailability,
  start_supported: z.boolean(),
});
export const ChannelOutboundUpdateRequest = z.object({
  policy: z.enum(["reply_only", "agent_may_start"]),
  targets: z.array(z.string().max(256)).max(64),
  expected_revision: z.string().min(1),
});
export const ChannelOutboundWriteResponse: z.ZodType<ChannelOutboundWriteResponse> =
  z.object({
    outbound: ChannelOutbound,
    revision: z.string(),
    warning: z.string().max(500).optional(),
  });
export const ChannelOutboundRejection = z.object({
  error: z
    .string()
    .max(500)
    .regex(/^[\x20-\x21\x23-\x25\x27-\x3B\x3D\x3F-\x5B\x5D-\x7E]*$/),
  code: z.enum([
    "invalid_targets",
    "too_many_targets",
    "platform_cannot_start",
    "platform_cannot_message_people",
    "stale_revision",
    "connect_first",
    "lookup_unavailable",
    "saved_live_mismatch",
    "program_access_refused",
  ]),
  target_errors: z
    .array(
      z.object({
        index: z.number().int().gte(0),
        target: z
          .string()
          .max(24)
          .regex(/^[\x20-\x21\x23-\x25\x27-\x3B\x3D\x3F-\x5B\x5D-\x7E]*$/),
        code: z.enum([
          "invalid_id",
          "wildcard_not_allowed",
          "username_not_allowed",
          "wrong_platform",
          "not_found",
          "unsupported_channel_kind",
          "cannot_message_people",
          "lookup_unavailable",
        ]),
        reason: z
          .string()
          .max(120)
          .regex(/^[\x20-\x21\x23-\x25\x27-\x3B\x3D\x3F-\x5B\x5D-\x7E]*$/)
          .optional(),
      })
    )
    .max(10)
    .optional(),
  omitted_count: z.number().int().gte(1).optional(),
});
export const ChannelProgramsSetting: z.ZodType<ChannelProgramsSetting> =
  z.object({
    allowed: z.boolean(),
    revision: ConfigurationRevision.regex(/^[a-f0-9]{64}$/),
  });
export const ProgramGit: z.ZodType<ProgramGit> = z.object({
  host: z.string().min(1).max(253),
  username: z
    .string()
    .regex(/^[A-Za-z0-9._@-]{1,64}$/)
    .optional(),
});
export const ProgramIdentityCheck: z.ZodType<ProgramIdentityCheck> = z.object({
  program_word: z.string().min(1).max(64),
  args: z.array(z.string().max(256)).max(16).optional(),
  timeout_seconds: z.number().int().gte(0).lte(30).optional(),
  max_output_bytes: z.number().int().optional(),
});
export const ProgramConnection: z.ZodType<ProgramConnection> = z.object({
  state: z.enum([
    "not_connected",
    "checking",
    "connected",
    "saved_not_checked",
    "check_failed",
  ]),
  generation: z.number().int().gte(0),
  account_label: z.string().min(1).max(128).optional(),
  checked_at: z.string().datetime({ offset: true }).optional(),
  message: z.string().max(500).optional(),
});
export const ProgramEntry: z.ZodType<ProgramEntry> = z.object({
  id: z.string().min(1).max(64),
  kind: z.enum(["preset", "custom"]),
  display_name: z.string().min(1).max(64),
  program_words: z.array(z.string()),
  token_variables: z.array(z.string()),
  network_sites: z.array(z.string()),
  git: ProgramGit.optional(),
  identity_check: ProgramIdentityCheck.optional(),
  connection: ProgramConnection,
  enabled_agent_ids: z.array(z.string()),
  revision: z.number().int().gte(0),
});
export const ProgramList: z.ZodType<ProgramList> = z.object({
  entries: z.array(ProgramEntry),
  web_chat_allowed: z.boolean(),
  revision: ConfigurationRevision.regex(/^[a-f0-9]{64}$/),
});
export const ProgramCustomRequest: z.ZodType<ProgramCustomRequest> = z
  .object({
    display_name: z.string(),
    program_words: z.array(z.string()),
    token_variables: z.array(z.string()),
    network_sites: z.array(z.string()),
    git: ProgramGit,
    identity_check: ProgramIdentityCheck,
    revision: z.number().int().gte(0),
  })
  .partial();
export const ProgramSettingsUpdate: z.ZodType<ProgramSettingsUpdate> = z.object(
  {
    web_chat_allowed: z.boolean(),
    revision: ConfigurationRevision.regex(/^[a-f0-9]{64}$/),
  }
);
export const ProgramCredentialRequest = z.object({
  value: z.string(),
  expected_generation: z.number().int().gte(0).optional(),
});
export const ChannelTestResponse = z
  .object({ success: z.boolean(), message: z.string() })
  .passthrough();
export const ChannelRouting = z.object({
  default_agent_id: z.string(),
  workspace_id: z.string(),
  bound: z.boolean(),
});
export const ChannelRoutingUpdateRequest = z.object({
  workspace_id: z.string().min(1).max(128),
  default_agent_id: z.string().min(1).max(128),
});
export const Mailbox: z.ZodType<Mailbox> = z.object({
  agent_id: z.string(),
  enabled: z.boolean(),
  workspace_id: z.string(),
  imap_host: z.string().optional(),
  imap_port: z.number().int().optional(),
  smtp_host: z.string().optional(),
  smtp_port: z.number().int().optional(),
  username: z.string().optional(),
  configured: z.boolean(),
  status: z.enum(["ok", "degraded"]).optional(),
  status_reason: z.string().min(1).max(1000).optional(),
  signature_html: z.string().max(16384).optional(),
  sent_folder_name: z.string().optional(),
  drafts_folder_name: z.string().optional(),
});
export const MailboxConfigureRequest = z.object({
  enabled: z.boolean(),
  imap_host: z.string(),
  imap_port: z.number().int().optional(),
  smtp_host: z.string(),
  smtp_port: z.number().int().optional(),
  username: z.string(),
  password: z.string().optional(),
  signature_html: z.string().max(16384).optional(),
  sent_folder_name: z.string().optional(),
  drafts_folder_name: z.string().optional(),
});
export const MailboxRemovalResult = z.object({
  outcome: z.enum(["removed", "removed_cleanup_pending"]),
  cleanup_intent: z.string().nullable(),
  cleanup_code: z.string().nullable(),
});
export const MailboxListResponse: z.ZodType<MailboxListResponse> = z.object({
  mailboxes: z.array(Mailbox),
});
export const MailboxCleanupRequest = z.object({
  cleanup_intent: z.string().min(1),
});
export const ConfigViewGateway: z.ZodType<ConfigViewGateway> = z
  .object({ log_level: z.string(), log_level_env_override: z.boolean() })
  .partial()
  .passthrough();
export const ConfigView: z.ZodType<ConfigView> = z
  .object({ gateway: ConfigViewGateway })
  .partial()
  .passthrough();
export const BearerToken = z.string();
export const RotateTokenResponse: z.ZodType<RotateTokenResponse> = z.object({
  token: BearerToken.min(72)
    .max(81)
    .regex(/^omnipus_([a-f0-9]{8}_)?[a-f0-9]{64}$/),
});
export const PendingRestartEntry = z
  .object({
    key: z.string(),
    persisted_value: z.unknown(),
    applied_value: z.unknown(),
    reason: z.enum(["restart_required", "apply_failed"]),
  })
  .passthrough();
export const GatewayRestartResponse = z
  .object({
    status: z.literal("restarting"),
    restart_id: z.string().min(1),
    drain_seconds: z.number().int().gte(0),
    message: z.string().optional(),
  })
  .passthrough();
export const GodModeStatus = z.object({
  enabled: z.boolean(),
  persisted: z.boolean(),
  available: z.boolean(),
  supported: z.boolean(),
});
export const GodModeUpdateRequest = z.object({ enabled: z.boolean() });
export const GodModeUpdateResponse = z.object({
  enabled: z.boolean(),
  restart_required: z.boolean(),
});
export const CredentialSetRequest = z.object({
  key: z.string(),
  value: z.string(),
});
export const CredentialRotateRequest = z.object({
  new_passphrase: z.string().min(1),
});
export const PackageElementRef: z.ZodType<PackageElementRef> = z.object({
  type: z.string().regex(/^[a-z][a-z_]{0,31}$/),
  id: z.string().min(1).max(512),
});
export const PackageExportRequest: z.ZodType<PackageExportRequest> = z.object({
  scope: z.enum(["agents", "pick", "workspace", "everything"]).optional(),
  agent_ids: z.array(z.string()),
  plan_id: z.string().uuid().optional(),
  roots: z.array(PackageElementRef).max(500).optional(),
  exclude: z.array(PackageElementRef).max(500).optional(),
  types: z.array(z.enum(["memory", "knowledge", "files"])).optional(),
});
export const PackageExportPlanRequest: z.ZodType<PackageExportPlanRequest> =
  z.object({
    scope: z.enum(["agents", "pick", "workspace", "everything"]),
    agent_ids: z.array(z.string()),
    roots: z.array(PackageElementRef).max(500).optional(),
    exclude: z.array(PackageElementRef).max(500).optional(),
    types: z.array(z.enum(["memory", "knowledge", "files"])).optional(),
  });
export const PackageItemRow: z.ZodType<PackageItemRow> = z.object({
  ref: z.string(),
  kind: z.string(),
  kind_label: z.string(),
  source_id: z.string(),
  name: z.string(),
  action: z.enum(["export", "add", "replace", "merge", "removed", "restore"]),
  agent_kind: z.enum(["main", "worker", "external_worker"]).optional(),
  owner: z.string().optional(),
  proposed_name: z.string().optional(),
  final_name: z.string().optional(),
  renamed: z.boolean().optional(),
  new_id: z.string().optional(),
  workspace_id: z.string().optional(),
  target_id: z.string().optional(),
  target_name: z.string().optional(),
  target_choices: z
    .array(z.object({ id: z.string(), name: z.string() }))
    .max(20)
    .optional(),
  bytes: z.number().int().gte(0).optional(),
  files: z
    .array(z.object({ path: z.string(), size: z.number().int().gte(0) }))
    .max(200)
    .optional(),
  file_count: z.number().int().gte(0).optional(),
  overwrites: z.array(z.string().min(1).max(512)).max(50).optional(),
  overwrite_count: z.number().int().gte(0).optional(),
  counts: z.record(z.number().int().gte(0)).optional(),
  details: z.array(z.string()).max(20).optional(),
  required_by: z.array(z.string()).optional(),
  requires: z.array(z.string()).optional(),
  secret_names: z.array(z.string()).optional(),
  address_check: z.boolean().optional(),
  open_target: z
    .enum(["agent", "workspace", "skills", "mcp_servers"])
    .optional(),
  exclude_effect: z.string().min(1).max(300).optional(),
});
export const PackageExportPlan: z.ZodType<PackageExportPlan> = z.object({
  plan_id: z.string().uuid(),
  created_at: z.string().datetime({ offset: true }),
  expires_at: z.string().datetime({ offset: true }),
  scope: z.enum(["agents", "pick", "workspace", "everything"]),
  elements: z.array(
    z.object({
      type: z.string(),
      source_id: z.string(),
      name: z.string(),
      kind: z.enum(["main", "worker", "external_worker"]),
      files: z.array(z.object({ path: z.string(), size: z.number().int() })),
      bytes: z.number().int(),
    })
  ),
  left_out: z.array(
    z.object({
      type: z.string(),
      reason: z.string(),
      message: z.string(),
      items: z.array(z.string()).optional(),
      source_id: z.string().optional(),
      ref: z.string().optional(),
      exclude_effect: z.string().min(1).max(300).optional(),
    })
  ),
  needs_secrets: z.array(
    z.object({
      name: z.string(),
      used_by: z.string(),
      kind: z.string(),
      used_by_ref: z.string().optional(),
    })
  ),
  disclosures: z.array(
    z.object({
      code: z.string(),
      message: z.string(),
      items: z.array(z.string()).optional(),
      refs: z.array(z.string()).optional(),
    })
  ),
  file_name: z.string(),
  items: z.array(PackageItemRow).optional(),
  size_estimate_bytes: z.number().int().gte(0).optional(),
  entry_count: z.number().int().gte(0).optional(),
});
export const PackageManifest: z.ZodType<PackageManifest> = z
  .object({
    format: z.literal("omnpkg"),
    format_version: z.number().int().gte(1),
    scope: z.enum([
      "workspace",
      "system",
      "custom",
      "agents",
      "pick",
      "everything",
    ]),
    elements: z.array(
      z
        .object({
          type: z.string(),
          schema: z.number().int().gte(1),
          source_id: z.string(),
          name: z.string(),
          files: z.array(z.string()),
          bytes: z.number().int().gte(0).optional(),
          ref: z.string().optional(),
          owner: z.string().optional(),
          requires: z.array(z.string()).optional(),
          executable: z.array(z.string()).optional(),
        })
        .passthrough()
    ),
    counts: z.record(z.number().int().gte(0)),
    files: z.record(
      z.object({
        sha256: z.string().regex(/^[0-9a-f]{64}$/),
        size: z.number().int().gte(0),
      })
    ),
    source_build: z.string(),
    created_at: z.string().datetime({ offset: true }),
    includes_sessions: z.boolean(),
    needs_secrets: z.array(
      z.object({
        name: z.string(),
        used_by: z.string(),
        kind: z.string(),
        used_by_ref: z.string().optional(),
      })
    ),
    left_out: z
      .array(
        z.object({
          type: z.string(),
          reason: z.string(),
          message: z.string(),
          items: z.array(z.string()).optional(),
          source_id: z.string().optional(),
          ref: z.string().optional(),
        })
      )
      .optional(),
    selection: z
      .object({
        scope: z.string(),
        agent_ids: z.array(z.string()),
        roots: z.array(z.string()),
        exclude: z.array(z.string()),
        types: z.array(z.string()),
      })
      .partial()
      .passthrough()
      .optional(),
  })
  .passthrough();
export const PackageImportPreview: z.ZodType<PackageImportPreview> = z.object({
  staging_id: z.string(),
  expires_at: z.string().datetime({ offset: true }),
  manifest: PackageManifest,
  will_add: z.array(
    z.object({
      type: z.string(),
      source_id: z.string(),
      source_name: z.string(),
      proposed_name: z.string(),
      renamed: z.boolean(),
    })
  ),
  skipped_elements: z.array(
    z.object({
      type: z.string(),
      source_id: z.string(),
      name: z.string().optional(),
      ref: z.string().optional(),
      reason: z.string().optional(),
    })
  ),
  warnings: z.array(
    z.object({
      code: z.string(),
      element_source_id: z.string().optional(),
      ref: z.string().optional(),
      message: z.string(),
      items: z.array(z.string()).optional(),
    })
  ),
  needs_secrets: z.array(
    z.object({
      name: z.string(),
      used_by: z.string(),
      kind: z.string(),
      used_by_ref: z.string().optional(),
    })
  ),
  items: z.array(PackageItemRow).optional(),
  needs_target_workspace: z.boolean().optional(),
  disclosures: z
    .array(
      z.object({
        code: z.string(),
        message: z.string(),
        items: z.array(z.string()).optional(),
        refs: z.array(z.string()).optional(),
      })
    )
    .optional(),
  mode: z.enum(["new", "replace", "merge"]).optional(),
  plan_digest: z
    .string()
    .regex(/^[0-9a-f]{64}$/)
    .optional(),
});
export const PackageImportSummary: z.ZodType<PackageImportSummary> = z.object({
  id: z.string(),
  imported_at: z.string().datetime({ offset: true }),
  undo_until: z.string().datetime({ offset: true }),
  state: z.enum([
    "applying",
    "committed",
    "undone",
    "partly_undone",
    "expired",
  ]),
  counts: z.record(z.number().int().gte(0)),
});
export const PackageImportList: z.ZodType<PackageImportList> = z.object({
  imports: z.array(PackageImportSummary),
});
export const PackageImportResult: z.ZodType<PackageImportResult> = z.object({
  mode: z.enum(["replace", "merge", "new"]),
  created: z.array(
    z.object({
      type: z.string(),
      source_id: z.string(),
      new_id: z.string(),
      name: z.string(),
      workspace_id: z.string(),
    })
  ),
  warnings: z.array(
    z.object({
      code: z.string(),
      element_source_id: z.string().optional(),
      message: z.string(),
      items: z.array(z.string()).optional(),
    })
  ),
  needs_secrets: z.array(
    z.object({ name: z.string(), used_by: z.string(), kind: z.string() })
  ),
  activation: z.enum(["active", "pending"]),
  activation_message: z.string().optional(),
  undo_until: z.string().datetime({ offset: true }).optional(),
  items: z.array(PackageItemRow).optional(),
  disclosures: z
    .array(
      z.object({
        code: z.string(),
        message: z.string(),
        items: z.array(z.string()).optional(),
        refs: z.array(z.string()).optional(),
      })
    )
    .optional(),
});
export const PackageImportState: z.ZodType<PackageImportState> = z.object({
  state: z.enum([
    "staging",
    "applying",
    "committed",
    "undone",
    "partly_undone",
    "expired",
  ]),
  result: PackageImportResult.optional(),
  undo_until: z.string().datetime({ offset: true }).optional(),
});
export const PackageImportDecision: z.ZodType<PackageImportDecision> = z.object(
  {
    ref: z.string().min(3).max(545),
    action: z.enum(["add", "replace", "merge"]),
    target_id: z.string().min(1).max(512).optional(),
  }
);
export const PackageImportApplyRequest: z.ZodType<PackageImportApplyRequest> =
  z.object({
    mode: z.enum(["replace", "merge", "new"]),
    workspace_id: z.string().optional(),
    plan_digest: z
      .string()
      .regex(/^[0-9a-f]{64}$/)
      .optional(),
    decisions: z.array(PackageImportDecision).max(2000).optional(),
  });
export const PackageImportUndoResult: z.ZodType<PackageImportUndoResult> =
  z.object({
    staging_id: z.string(),
    warnings: z
      .array(
        z.object({
          code: z.string(),
          element_source_id: z.string().optional(),
          message: z.string(),
          items: z.array(z.string()).optional(),
        })
      )
      .optional(),
    removed_items: z.array(PackageItemRow),
    leftovers: z.array(z.string()).max(50).optional(),
    leftover_count: z.number().int().gte(0).optional(),
    kept_items: z.array(
      z.object({
        ref: z.string(),
        kind: z.string(),
        name: z.string(),
        target_id: z.string().optional(),
        holds: z.string().optional(),
        reason: z.enum([
          "changed_since_import",
          "changed_during_undo",
          "holds_changed_item",
          "final_state_not_recorded",
          "removal_interrupted",
          "too_many_parts",
          "no_change_check",
          "unverified_item",
        ]),
      })
    ),
  });
export const PackageCatalog = z.object({
  scopes: z.array(
    z.object({
      scope: z.enum(["agents", "pick", "workspace", "everything"]),
      label: z.string(),
      available: z.boolean(),
      unavailable_reason: z.string().optional(),
      default_types: z
        .array(z.enum(["memory", "knowledge", "files"]))
        .optional(),
    })
  ),
  kinds: z.array(
    z.object({
      kind: z.string(),
      label_one: z.string(),
      label_many: z.string(),
      available: z.boolean(),
      unavailable_reason: z.string().optional(),
      root_eligible: z.boolean().optional(),
      include_option: z.string().optional(),
    })
  ),
  items: z.array(
    z.object({
      ref: z.string(),
      kind: z.string(),
      id: z.string(),
      name: z.string(),
      exportable: z.boolean(),
      reason: z.string().optional(),
      agent_kind: z.enum(["main", "worker", "external_worker"]).optional(),
      requires: z.array(z.string()),
      owner: z.string().optional(),
      exclude_effect: z.string().min(1).max(300).optional(),
      bytes: z.number().int().gte(0).optional(),
    })
  ),
  options: z.array(
    z.object({
      type: z.string(),
      label: z.string(),
      description: z.string(),
      available: z.boolean(),
      unavailable_reason: z.string().optional(),
      owner_kinds: z.array(z.string()),
      default_on: z.boolean().optional(),
    })
  ),
});
export const PackageImportPlanRequest: z.ZodType<PackageImportPlanRequest> =
  z.object({
    mode: z.enum(["new", "replace", "merge"]),
    decisions: z.array(PackageImportDecision).max(2000).optional(),
  });
export const StorageStats = z
  .object({
    workspace_size_bytes: z.number().int().gte(0),
    session_count: z.number().int().gte(0),
    memory_entry_count: z.number().int().gte(0),
    oldest_session_date: z.string().datetime({ offset: true }).optional(),
    warnings: z.array(z.string()).optional(),
  })
  .passthrough();
export const ClearAllSessionsResponse = z
  .object({
    status: z.literal("cleared"),
    count: z.number().int().gte(0),
    warnings: z.array(z.string()).optional(),
  })
  .passthrough();
export const GatewayStatus = z.object({
  online: z.boolean(),
  agent_count: z.number().int().gte(0),
  channel_count: z.number().int().gte(0),
  daily_cost: z.number().gte(0),
  version: z.string().optional(),
});
export const ProviderDependent: z.ZodType<ProviderDependent> = z
  .object({
    id: z.string(),
    name: z.string(),
    role: z.enum([
      "primary",
      "fallback",
      "passthrough",
      "recap",
      "image",
      "voice",
    ]),
  })
  .passthrough();
export const Provider: z.ZodType<Provider> = z.object({
  id: z.string(),
  name: z.string(),
  display_name: z.string().optional(),
  status: z.enum([
    "connected",
    "disconnected",
    "error",
    "unknown-provider",
    "signed_in",
    "expired",
  ]),
  protocol: z
    .enum(["openai-compatible", "anthropic", "google", "ollama", "bedrock"])
    .optional(),
  custom: z.boolean().optional(),
  company: z.string().optional(),
  region: z.string().optional(),
  locality: z.enum(["local", "cloud"]).optional(),
  auth_method: z.enum(["api_key", "sign_in"]),
  account_label: z.string().max(128).optional(),
  dependents: z.array(ProviderDependent),
  backs_default: z.boolean(),
  updated_at: z.string().datetime({ offset: true }).optional(),
  models: z.array(z.string()),
  has_models_endpoint: z.boolean().optional(),
  has_api_key: z.boolean().optional(),
  warning: z.string().optional(),
  error: z.string().optional(),
  validation: ProviderValidation.optional(),
});
export const CatalogResizeLimits: z.ZodType<CatalogResizeLimits> = z.object({
  long_edge_px: z.number().int().gte(1),
  max_bytes: z.number().int().gte(1),
  max_patches: z.number().int().gte(1).optional(),
});
export const CatalogProtocol: z.ZodType<CatalogProtocol> = z.object({
  protocol: z.enum([
    "openai-compatible",
    "anthropic",
    "google",
    "ollama",
    "bedrock",
  ]),
  api: z.string(),
});
export const CatalogProviderRegion: z.ZodType<CatalogProviderRegion> = z.object(
  {
    id: z.string().min(1),
    group: z.enum(["", "us", "eu", "apac", "jp", "au", "global"]),
  }
);
export const CatalogModelReasoning: z.ZodType<CatalogModelReasoning> = z.object(
  { levels: z.array(z.string().min(1).max(32)), switch: z.boolean() }
);
export const CatalogModel: z.ZodType<CatalogModel> = z.object({
  id: z.string().min(1).max(256),
  name: z.string().min(1),
  release_date: z.string().optional(),
  context_window: z.number().int().gte(0),
  max_output_tokens: z.number().int().gte(0),
  input_modalities: z
    .array(z.enum(["text", "image", "pdf", "audio", "video"]))
    .min(1),
  tool_call: z.boolean(),
  status: z.enum(["active", "retired"]),
  disputed: z.boolean().optional(),
  inference_profiles: z
    .array(z.enum(["us", "eu", "apac", "jp", "au", "global"]))
    .optional(),
  window_source: ContextWindowSource.optional(),
  window_unknown: z.boolean().optional(),
  reasoning: CatalogModelReasoning.optional(),
});
export const CatalogProvider: z.ZodType<CatalogProvider> = z.object({
  id: z.string().min(1).max(64),
  name: z.string().min(1),
  company: z.string().min(1),
  api: z.string(),
  protocol: z
    .enum(["openai-compatible", "anthropic", "google", "ollama", "bedrock"])
    .optional(),
  protocols: z.array(CatalogProtocol).optional(),
  env: z.array(z.string()).optional(),
  region: z.string().optional(),
  regions: z.array(CatalogProviderRegion).optional(),
  plan: z.string().optional(),
  tier: z.enum(["popular", "standard", "unsupported"]),
  unsupported_reason: z
    .enum(["cloud-iam", "deployment-url", "withdrawn"])
    .optional(),
  auth_methods: z.array(z.enum(["api_key", "sign_in"])).min(1),
  aliases: z.array(z.string()),
  locality: z.enum(["local", "cloud"]),
  resize_limits: CatalogResizeLimits.optional(),
  models: z.array(CatalogModel),
});
export const ProvidersCatalog: z.ZodType<ProvidersCatalog> = z.object({
  schema_version: z.literal("2.0.0"),
  version: z.string().regex(/^v\d{4}\.\d{1,2}\.\d{1,2}(\.\d+)?$/),
  updated_at: z.string().datetime({ offset: true }),
  source: z.string().min(1),
  default_resize_limits: CatalogResizeLimits,
  providers: z.array(CatalogProvider).min(1),
  served_from: z.enum(["embedded", "pulled"]),
  stale: z.boolean(),
});
export const DefaultModel: z.ZodType<DefaultModel> = z.object({
  provider: z.string().max(64),
  model: z.string().max(256),
  reasoning_effort: z.string().max(32).optional(),
  context_window: z.number().int().gte(0).optional(),
  window_source: ContextWindowSource.optional(),
  window_unknown: z.boolean().optional(),
});
export const DefaultModelUpdateRequest: z.ZodType<DefaultModelUpdateRequest> =
  z.object({
    provider: z.string().min(1).max(64),
    model: z.string().min(1).max(256),
    reasoning_effort: z.string().max(32).optional(),
  });
export const ImageModel = z.object({
  provider: z.string().min(1).max(64),
  model: z.string().min(1).max(256),
  state: z.enum(["ready", "unavailable"]),
  reason: z
    .enum(["provider_missing", "not_connected", "address_changed"])
    .optional(),
});
export const ImageModelUpdateRequest = z.object({
  provider: z.string().min(1).max(64),
  model: z.string().min(1).max(256),
});
export const ImageModelList = z.object({
  groups: z.array(
    z.object({
      provider: z.string().min(1).max(64),
      name: z.string().min(1),
      list_failed: z.boolean(),
      models: z.array(
        z.object({
          id: z.string().min(1).max(256),
          name: z.string().min(1),
          can_change: z.boolean().optional(),
        })
      ),
    })
  ),
});
export const ProviderUpdateRequest = z
  .object({
    protocol: z.enum([
      "openai-compatible",
      "anthropic",
      "google",
      "ollama",
      "bedrock",
    ]),
    auth_method: z.enum(["api_key", "sign_in"]),
    api_base: z.string().max(2048),
    region: z.string().max(128),
    api_key: z.string(),
    model: z.string(),
    models: z.array(z.string().min(1).max(256)).max(500),
  })
  .partial();
export const ProviderDeleteRequest: z.ZodType<ProviderDeleteRequest> = z
  .object({ new_default: DefaultModelUpdateRequest })
  .partial();
export const ProviderDeleteResponse: z.ZodType<ProviderDeleteResponse> =
  z.object({
    deleted: z.boolean(),
    dependents: z.array(ProviderDependent),
    default_changed: z.boolean(),
    new_default: DefaultModelUpdateRequest.optional(),
  });
export const SignInStartResponseDeviceCode =
  z.object({
    method: z.literal("device_code"),
    verification_url: z.string().url(),
    user_code: z.string().min(1).max(16),
    device_auth_id: z.string().min(1).max(64),
    expires_at: z.string().datetime({ offset: true }),
    interval_seconds: z.number().int().gte(1).lte(30),
  }) satisfies z.ZodType<SignInStartResponseDeviceCode>;
export const SignInStartResponse =
  SignInStartResponseDeviceCode satisfies z.ZodType<SignInStartResponse>;
export const SignInStatus = z.object({
  state: z.enum(["not_signed_in", "pending", "signed_in", "expired"]),
  account_label: z.string().max(128).optional(),
  expires_at: z.string().datetime({ offset: true }).optional(),
  reason: z.string().max(200).optional(),
});
export const SignInPollRequest = z.object({
  device_auth_id: z.string().min(1).max(64),
});
export const SignInPollResponse = z.object({
  state: z.enum(["pending", "signed_in", "expired", "denied"]),
  interval_seconds: z.number().int().gte(1).lte(30).optional(),
});
export const EntitlementModel: z.ZodType<EntitlementModel> = z.object({
  id: z.string().min(1).max(256),
  entitled: z.boolean(),
  limits: z.enum(["known", "unknown"]),
});
export const EntitlementResponse: z.ZodType<EntitlementResponse> = z.object({
  models: z.array(EntitlementModel),
  checked_at: z.string().datetime({ offset: true }),
  cached: z.boolean(),
});
export const SlashCommand = z.object({
  name: z.string(),
  label: z.string(),
  description: z.string(),
  usage: z.string().optional(),
  argument_hint: z.string().optional(),
  aliases: z.array(z.string()).optional(),
  available_while_streaming: z.boolean().optional(),
  delivery: z.enum(["client", "agent"]),
});
export const SkillCategory = z.enum([
  "tools",
  "business",
  "development",
  "testing_security",
  "data_ai",
  "devops",
  "documentation",
  "content_media",
  "research",
  "lifestyle",
  "databases",
  "blockchain",
  "uncategorised",
]);
export const Skill: z.ZodType<Skill> = z.object({
  has_local_changes: z.boolean(),
  revision: ConfigurationRevision.regex(/^[a-f0-9]{64}$/),
  category: SkillCategory,
  trust_approved: z.boolean(),
  load_error: z.string().optional(),
  persistence_status: ConfigurationPersistenceStatus.optional(),
  activation_status: ConfigurationActivationStatus.optional(),
  changed_fields: z.array(z.string()).optional(),
  error_stage: z.string().optional(),
  message: z.string().optional(),
  id: z.string(),
  name: z.string(),
  version: z.string(),
  description: z.string().optional(),
  author: z.string().optional(),
  source: z.enum(["builtin", "global", "workspace"]).optional(),
  full_tokens: z.number().int().gte(0).optional(),
  verified: z.boolean(),
  status: z.enum(["active", "disabled", "inactive", "error"]),
  agent_assignment: z.string().optional(),
  argument_hint: z.string().optional(),
  last_invoked: z.string().datetime({ offset: true }).nullish(),
});
export const SkillSearchResult = z.object({
  slug: z.string(),
  display_name: z.string().optional(),
  summary: z.string().optional(),
  version: z.string().optional(),
  score: z.number().optional(),
  registry_name: z.string().optional(),
  owner_handle: z.string().optional(),
});
export const ConfigurationMutationFailureState: z.ZodType<ConfigurationMutationFailureState> =
  z.object({
    revision: ConfigurationRevision.regex(/^[a-f0-9]{64}$/).optional(),
    persistence_status: ConfigurationPersistenceStatus,
    activation_status: ConfigurationActivationStatus,
    changed_fields: z.array(z.string()),
    error_stage: z.string(),
    message: z.string(),
  });
export const SkillMarketplaceStatus = z.object({
  enabled: z.boolean(),
  registries: z.array(z.object({ name: z.string(), enabled: z.boolean() })),
});
export const SkillInstallRequest = z.union([z.unknown(), z.unknown()]);
export const SkillInstallReviewStatus: z.ZodType<SkillInstallReviewStatus> =
  z.object({
    review_id: z.string().min(1).max(128),
    state: z.enum([
      "staged",
      "publishing",
      "installed",
      "failed",
      "expired",
      "cancelled",
    ]),
    revision: ConfigurationRevision.regex(/^[a-f0-9]{64}$/),
    installed_revision: z
      .string()
      .regex(/^[a-f0-9]{64}$/)
      .nullable(),
    replaced_revision: z
      .string()
      .regex(/^[a-f0-9]{64}$/)
      .nullable(),
    reason: z.string().max(500).optional(),
  });
export const SkillInstallReview: z.ZodType<SkillInstallReview> = z.object({
  review_id: z.string().min(1).max(128),
  name: z.string().min(1),
  version: z.string(),
  revision: ConfigurationRevision.regex(/^[a-f0-9]{64}$/),
  verification: z.enum([
    "matched",
    "no_registry_hash",
    "mismatch",
    "unavailable",
  ]),
  verified: z.boolean(),
  suggested_category: z
    .enum([
      "tools",
      "business",
      "development",
      "testing_security",
      "data_ai",
      "devops",
      "documentation",
      "content_media",
      "research",
      "lifestyle",
      "databases",
      "blockchain",
      "uncategorised",
    ])
    .nullable(),
  replaces_existing: z.boolean(),
  has_local_changes_to_replace: z.boolean(),
  expires_at: z.string().datetime({ offset: true }),
});
export const SkillCopyRequest: z.ZodType<SkillCopyRequest> = z.object({
  new_id: z
    .string()
    .max(64)
    .regex(/^[a-zA-Z0-9]+(-[a-zA-Z0-9]+)*$/),
  category: SkillCategory.optional(),
});
export const SkillCategoryUpdateRequest: z.ZodType<SkillCategoryUpdateRequest> =
  z.object({ category: SkillCategory });
export const SkillTrustApprovalRequest: z.ZodType<SkillTrustApprovalRequest> =
  z.object({ revision: ConfigurationRevision.regex(/^[a-f0-9]{64}$/) });
export const SkillTrustApproval: z.ZodType<SkillTrustApproval> = z.object({
  key: z.string().min(1),
  revision: ConfigurationRevision.regex(/^[a-f0-9]{64}$/),
  approved_by: z.string().min(1),
  approved_at: z.string().datetime({ offset: true }),
});
export const ActivityEvent: z.ZodType<ActivityEvent> = z
  .object({
    id: z.string(),
    type: z.enum(["session_start", "task_created", "task_updated"]),
    agent_id: z.string().optional(),
    agent_name: z.string().optional(),
    timestamp: z.string().datetime({ offset: true }),
    summary: z.string().optional(),
  })
  .passthrough();
export const uploadFiles_Body = z
  .object({
    session_id: z.string(),
    workspace_id: z.string(),
    files: z.array(z.instanceof(File)),
  })
  .partial()
  .passthrough();
export const UploadedFile: z.ZodType<UploadedFile> = z.object({
  name: z.string(),
  path: z.string(),
  size: z.number().int().gte(0),
  content_type: z.string(),
  ref: z.string().optional(),
});
export const UploadFilesResponse: z.ZodType<UploadFilesResponse> = z
  .object({ files: z.array(UploadedFile) })
  .passthrough();
export const AppStateIdentityAccount: z.ZodType<AppStateIdentityAccount> =
  z.object({
    label: z.string(),
    email_masked: z.string(),
    org: z.string().nullable(),
  });
export const AppStateIdentity: z.ZodType<AppStateIdentity> = z.object({
  mode: z.enum(["local", "platform"]),
  edition: z.enum(["core", "desktop", "hosted"]),
  signed_in: z.boolean(),
  account: AppStateIdentityAccount.optional(),
  blocked_reason: z
    .enum([
      "none",
      "signed_out",
      "expired",
      "revoked",
      "no_account",
      "subject_mismatch",
      "unreachable",
    ])
    .optional(),
});
export const AppState: z.ZodType<AppState> = z.object({
  onboarding_complete: z.boolean(),
  identity: AppStateIdentity,
  last_doctor_run: z.string().datetime({ offset: true }).optional(),
  last_doctor_score: z.number().int().gte(0).lte(100).optional(),
  god_mode_available: z.boolean().optional(),
  god_mode_opted_in: z.boolean().optional(),
  dev_mode_bypass: z.boolean().optional(),
  video_embed_hosts: z.array(z.string().min(1).max(253)).max(16).optional(),
});
export const AppStatePatchRequest = z
  .object({ onboarding_complete: z.boolean() })
  .partial();
export const UserContextResponse = z.object({ content: z.string() });
export const UserContextRequest = z.object({ content: z.string().max(262144) });
export const DoctorIssue: z.ZodType<DoctorIssue> = z.object({
  id: z.string(),
  severity: z.enum(["high", "medium", "low"]),
  title: z.string(),
  description: z.string(),
  recommendation: z.string(),
  action_link: z.string().optional(),
  action_label: z.string().optional(),
});
export const DoctorResult: z.ZodType<DoctorResult> = z.object({
  score: z.number().int().gte(0).lte(100),
  issues: z.array(DoctorIssue).max(100),
  checked_at: z.string().datetime({ offset: true }),
});
export const DevicePending: z.ZodType<DevicePending> = z.object({
  device_id: z.string(),
  fingerprint: z.string(),
  pairing_code: z.string(),
  device_name: z.string(),
  created_at: z.string().datetime({ offset: true }),
  expires_at: z.string().datetime({ offset: true }),
});
export const DevicePaired: z.ZodType<DevicePaired> = z.object({
  device_id: z.string(),
  fingerprint: z.string(),
  device_name: z.string(),
  paired_at: z.string().datetime({ offset: true }),
  last_seen_at: z.string().datetime({ offset: true }),
  status: z.enum(["active", "revoked"]),
});
export const DevicesResponse: z.ZodType<DevicesResponse> = z.object({
  pending: z.array(DevicePending).max(100),
  paired: z.array(DevicePaired).max(100),
});
export const Todo: z.ZodType<Todo> = z.object({
  text: z.string().min(1).max(500),
  active_form: z.string().superRefine((value, ctx) => {
    if (Array.from(value).length > 500) {
      ctx.addIssue({
        code: z.ZodIssueCode.too_big,
        maximum: 500,
        type: "string",
        inclusive: true,
        exact: false,
      });
    }
  }).optional(),
  status: z.enum(["pending", "in_progress", "completed"]),
});
export const AcceptanceCriterion: z.ZodType<AcceptanceCriterion> = z.object({
  id: z.string().optional(),
  kind: z.enum(["check", "prose", "behavior"]),
  judgment: z.enum(["boolean", "quantitative", "artifact"]),
  provenance: z.enum(["stated", "workspace", "floor", "inferred"]).optional(),
  text: z.string().min(1).max(1000),
  check: z
    .object({
      command: z.string().min(1),
      expected_exit_code: z.number().int().gte(0).lte(255),
    })
    .optional(),
  behavior: z
    .object({
      tool: z.string().min(1),
      min_count: z.number().int().gte(0).optional().default(1),
      max_count: z.number().int().gte(0).optional(),
      scope: z
        .enum(["attempt", "task_session"])
        .optional()
        .default("task_session"),
    })
    .strict()
    .refine(
      (behavior) =>
        behavior.max_count === undefined ||
        behavior.max_count >= behavior.min_count,
      {
        message: "max_count must be >= min_count when present (AcceptanceCriterion.yaml behavior; ADR-052 DS-7 row 6)",
        path: ["max_count"],
      },
    )
    .optional(),
  author: z.object({ kind: z.enum(["agent", "user"]), id: z.string().min(1) }),
  status: z.enum(["pending", "met", "unmet"]),
  clause_count: z.number().int().gte(1).optional(),
});
export const TaskApprovedLogin: z.ZodType<TaskApprovedLogin> = z.object({
  reference: z.string().min(1).max(256),
  site: z.string().min(1).max(300),
  label: z.string().min(1).max(40),
  approved_at: z.string().datetime({ offset: true }),
  valid: z.boolean(),
});
export const TaskTrigger: z.ZodType<TaskTrigger> = z.object({
  type: z.enum(["manual", "once", "recurring"]),
  config: z
    .object({
      at_ms: z.number().int(),
      rrule: z.string().max(512),
      dtstart_ms: z.number().int(),
      tz: z.string(),
    })
    .partial()
    .passthrough(),
});
export const Task: z.ZodType<Task> = z
  .object({
    id: z.string(),
    title: z.string().min(1).max(200),
    description: z.string().max(2000).optional(),
    prompt: z.string().max(10000).optional(),
    action: z.literal("llm"),
    status: z.enum([
      "inbox",
      "next",
      "in_progress",
      "blocked",
      "done",
      "failed",
    ]),
    agent_id: z.string().optional(),
    cancel_reason: z.literal("stopped_by_user").nullish(),
    agent_name: z.string().optional(),
    run_isolated: z.boolean().optional(),
    priority: z.number().int().gte(1).lte(5).optional().default(3),
    blocked_by: z.array(z.string()).optional(),
    todos: z.array(Todo).optional(),
    parent_task_id: z.string().optional(),
    workspace_id: z.string(),
    tags: z.array(z.string().max(64)).max(16).optional(),
    plan_id: z.string().optional(),
    write_set: z.array(z.string()).optional(),
    stream: z.string().optional(),
    is_join: z.boolean().optional(),
    judge_rounds: z.number().int().gte(0).optional(),
    goal_max_rounds: z.number().int().gte(1).optional(),
    criteria: z.array(AcceptanceCriterion).optional(),
    dod: z.array(AcceptanceCriterion).optional(),
    attempt_count: z.number().int().gte(0).optional(),
    max_attempts: z.number().int().gte(1).nullish(),
    effective_max_attempts: z.number().int().gte(1).optional(),
    approved_logins: z.array(TaskApprovedLogin).max(20).optional(),
    trigger: TaskTrigger.optional(),
    due: z.string().datetime({ offset: true }).optional(),
    surface: z.enum(["user", "heartbeat"]).optional().default("user"),
    source_channel: z.string().optional(),
    source_chat_id: z.string().optional(),
    session_id: z.string().optional(),
    result: z.string().max(50000).optional(),
    artifacts: z.array(z.string()).optional(),
    owner: z.string(),
    created_by: z.string(),
    created_at: z.string().datetime({ offset: true }),
    updated_at: z.string().datetime({ offset: true }),
    started_at: z.string().datetime({ offset: true }).optional(),
    completed_at: z.string().datetime({ offset: true }).optional(),
    last_activity_at: z.string().datetime({ offset: true }).optional(),
    assignee_warning: z
      .object({ message: z.string().max(2000), field: z.literal("agent_id") })
      .optional(),
    rollup: z
      .array(
        z.object({
          agent_id: z.string(),
          label: z.string(),
          status: z.enum([
            "inbox",
            "next",
            "in_progress",
            "blocked",
            "done",
            "failed",
          ]),
        })
      )
      .optional(),
  })
  .passthrough();
export const AcceptanceCriterionInput: z.ZodType<AcceptanceCriterionInput> =
  z.object({
    id: z.string().optional(),
    kind: z.enum(["check", "prose", "behavior"]).optional(),
    judgment: z.enum(["boolean", "quantitative", "artifact"]).optional(),
    provenance: z.enum(["stated", "workspace", "floor", "inferred"]).optional(),
    text: z.string().min(1).max(1000),
    check: z
      .object({
        command: z.string().min(1),
        expected_exit_code: z.number().int().gte(0).lte(255),
      })
      .optional(),
    behavior: z
      .object({
        tool: z.string().min(1),
        min_count: z.number().int().gte(0).optional().default(1),
        max_count: z.number().int().gte(0).optional(),
        scope: z
          .enum(["attempt", "task_session"])
          .optional()
          .default("task_session"),
      })
      .strict()
      .refine(
        (behavior) =>
          behavior.max_count === undefined ||
          behavior.max_count >= behavior.min_count,
        {
          message: "max_count must be >= min_count when present (AcceptanceCriterion.yaml behavior; ADR-052 DS-7 row 6)",
          path: ["max_count"],
        },
      )
      .optional(),
    author: z.object({
      kind: z.enum(["agent", "user"]),
      id: z.string().min(1),
    }),
    status: z.enum(["pending", "met", "unmet"]),
    clause_count: z.number().int().gte(1).optional(),
  });
export const TaskCreateRequest: z.ZodType<TaskCreateRequest> = z.object({
  title: z.string().min(1).max(200),
  prompt: z.string().max(10000).optional(),
  description: z.string().max(2000).optional(),
  action: z.literal("llm"),
  agent_id: z.string().optional(),
  run_isolated: z.boolean().optional().default(false),
  priority: z.number().int().gte(1).lte(5).optional().default(3),
  approved_login_references: z
    .array(z.string().min(1).max(256))
    .max(20)
    .optional(),
  trigger: TaskTrigger.optional(),
  blocked_by: z.array(z.string()).optional(),
  todos: z.array(Todo).optional(),
  parent_task_id: z.string().optional(),
  workspace_id: z.string(),
  tags: z.array(z.string().max(64)).max(16).optional(),
  plan_id: z.string().optional(),
  write_set: z.array(z.string()).optional(),
  stream: z.string().optional(),
  is_join: z.boolean().optional(),
  criteria: z.array(AcceptanceCriterionInput).optional(),
  dod: z.array(AcceptanceCriterionInput).optional(),
  max_attempts: z.number().int().gte(1).nullish(),
  due: z.string().datetime({ offset: true }).optional(),
  surface: z.enum(["user", "heartbeat"]).optional().default("user"),
  source_channel: z.string().optional(),
  source_chat_id: z.string().optional(),
});
export const DayBucket: z.ZodType<DayBucket> = z.object({
  day_start_ms: z.number().int(),
  day_end_ms: z.number().int(),
  count: z.number().int(),
  first_ms: z.number().int(),
  interval_ms: z.number().int().nullable(),
  run_counts: z
    .object({
      scheduled: z.number().int(),
      in_progress: z.number().int(),
      done: z.number().int(),
      failed: z.number().int(),
      skipped: z.number().int(),
    })
    .optional(),
});
export const TaskOccurrenceSet: z.ZodType<TaskOccurrenceSet> = z.object({
  task_id: z.string(),
  occurrences_ms: z.array(z.number().int()),
  day_buckets: z.array(DayBucket),
  occurrence_runs: z
    .array(
      z.object({
        occurrence_ms: z.number().int(),
        status: z.enum(["in_progress", "done", "failed", "skipped", "missed"]),
        run_id: z.string(),
        session_id: z.string(),
        has_result: z.boolean(),
      })
    )
    .optional(),
  truncated: z.boolean(),
});
export const TaskUpdateRequest: z.ZodType<TaskUpdateRequest> = z
  .object({
    title: z.string().min(1).max(200),
    run_isolated: z.boolean(),
    description: z.string().max(2000),
    prompt: z.string().max(10000),
    status: z.enum([
      "inbox",
      "next",
      "in_progress",
      "blocked",
      "done",
      "failed",
    ]),
    agent_id: z.string(),
    priority: z.number().int().gte(1).lte(5),
    blocked_by: z.array(z.string()),
    todos: z.array(Todo),
    approved_login_references: z.array(z.string().min(1).max(256)).max(20),
    trigger: TaskTrigger,
    due: z.string().datetime({ offset: true }),
    clear_due: z.boolean(),
    tags: z.array(z.string().max(64)).max(16),
    plan_id: z.string(),
    write_set: z.array(z.string()),
    stream: z.string(),
    is_join: z.boolean(),
    criteria: z.array(AcceptanceCriterionInput),
    dod: z.array(AcceptanceCriterionInput),
    max_attempts: z.number().int().gte(1).nullable(),
    surface: z.enum(["user", "heartbeat"]),
    result: z.string().max(50000),
    artifacts: z.array(z.string()),
    started_at: z.string().datetime({ offset: true }),
    completed_at: z.string().datetime({ offset: true }),
  })
  .partial();
export const EvidenceRecord = z.object({
  id: z.string(),
  task_id: z.string(),
  criterion_id: z.string(),
  attempt: z.number().int().gte(1),
  command: z.string(),
  exit_code: z.number().int(),
  output: z.string(),
  truncated: z.boolean(),
  timed_out: z.boolean(),
  policy_denied: z.boolean(),
  recorded_at: z.string().datetime({ offset: true }),
});
export const TaskRun = z.object({
  run_id: z.string(),
  task_id: z.string(),
  occurrence_ms: z.number().int().nullable(),
  status: z.enum(["in_progress", "done", "failed", "skipped", "missed"]),
  result: z.string().max(50000).optional(),
  session_id: z.string(),
  kind: z.enum(["scheduled", "manual"]),
  recipient_session_ids: z.array(z.string().min(1).max(255)).max(2).optional(),
  started_at: z.string().datetime({ offset: true }),
  ended_at: z.string().datetime({ offset: true }).nullable(),
});
export const RunNowRequest = z
  .object({ occurrence_ms: z.number().int().nullable() })
  .partial();
export const McpServer = z
  .object({
    id: z.string(),
    name: z.string(),
    transport: z.enum(["stdio", "sse", "http"]),
    status: z.enum(["connected", "disconnected", "error"]),
    status_reason: z.string().min(1).max(1000).optional(),
    tool_count: z.number().int().gte(0),
    tools: z.array(z.string()).optional(),
    enabled: z.boolean().optional(),
    command: z.string().optional(),
    url: z.string().optional(),
    args: z.array(z.string()).optional(),
    env_file: z.string().optional(),
    env_keys: z.array(z.string()).optional(),
    header_names: z.array(z.string()).optional(),
    missing_secrets: z.array(z.string()).optional(),
  })
  .passthrough();
export const McpServerCreate = z.object({
  name: z.string(),
  command: z.string().optional(),
  url: z.string().optional(),
  args: z.array(z.string()).optional(),
  transport: z.enum(["stdio", "sse", "http"]),
  env: z.record(z.string()).optional(),
  headers: z.record(z.string()).optional(),
  env_file: z.string().optional(),
});
export const McpServerUpdate = z
  .object({
    enabled: z.boolean(),
    command: z.string(),
    url: z.string(),
    args: z.array(z.string()),
    env: z.record(z.string()),
    headers: z.record(z.string()),
    env_file: z.string(),
  })
  .partial();
export const McpServerTestResponse = z.object({
  success: z.boolean(),
  message: z.string(),
  tool_count: z.number().int().gte(0).optional(),
  tools: z.array(z.string()).optional(),
});
export const McpServerToolsResponse = z.object({ tools: z.array(z.string()) });
export const McpToolsListResponse = z.array(
  z
    .object({
      id: z.string(),
      name: z.string(),
      enabled: z.boolean(),
      command: z.string().optional(),
      args: z.array(z.string()).optional(),
    })
    .passthrough()
);
export const McpToolCallRequest = z.object({
  server_id: z.string(),
  tool_name: z.string(),
  arguments: z.object({}).partial().passthrough().optional(),
});
export const McpToolCallResponse = z.object({
  result: z.unknown(),
  error: z.string().optional(),
});
export const ScheduleTrigger: z.ZodType<ScheduleTrigger> = z.object({
  kind: z.enum(["at", "every", "cron"]),
  cron_expr: z.string().optional(),
  every_ms: z.number().int().gte(1000).optional(),
  at_ms: z.number().int().optional(),
});
export const ScheduleState: z.ZodType<ScheduleState> = z
  .object({
    next_run_at_ms: z.number().int(),
    last_run_at_ms: z.number().int(),
    last_status: z.string(),
    last_error: z.string(),
    consecutive_failures: z.number().int(),
    running: z.boolean(),
  })
  .partial();
export const ScheduleRunRecord: z.ZodType<ScheduleRunRecord> = z.object({
  ran_at_ms: z.number().int(),
  status: z.enum(["ok", "error", "skipped", "timeout"]),
  error: z.string().optional(),
  session_id: z.string().optional(),
  duration_ms: z.number().int().optional(),
});
export const Schedule: z.ZodType<Schedule> = z.object({
  id: z.string(),
  name: z.string().min(1),
  enabled: z.boolean(),
  owner_agent_id: z.string().min(1),
  created_by: z.string().optional(),
  trigger: ScheduleTrigger,
  message: z.string().min(1),
  run_isolated: z.boolean().optional(),
  session_id: z.string().optional(),
  state: ScheduleState,
  runs: z.array(ScheduleRunRecord).optional(),
  created_at_ms: z.number().int(),
  updated_at_ms: z.number().int(),
});
export const ScheduleList: z.ZodType<ScheduleList> = z.object({
  schedules: z.array(Schedule),
});
export const ScheduleCreate: z.ZodType<ScheduleCreate> = z.object({
  name: z.string().min(1),
  owner_agent_id: z.string().min(1),
  trigger: ScheduleTrigger,
  message: z.string().min(1),
  run_isolated: z.boolean().optional().default(false),
  enabled: z.boolean().optional(),
});
export const ScheduleUpdate: z.ZodType<ScheduleUpdate> = z
  .object({
    name: z.string().min(1),
    owner_agent_id: z.string().min(1),
    trigger: ScheduleTrigger,
    message: z.string().min(1),
    run_isolated: z.boolean().default(false),
    enabled: z.boolean(),
  })
  .partial();
export const ScheduleRunResult = z.object({
  schedule_id: z.string(),
  status: z.enum(["ok", "error", "skipped", "timeout"]),
  session_id: z.string().optional(),
  error: z.string().optional(),
});
export const NotificationKind = z.enum([
  "approval_requested",
  "question_asked",
  "goal_paused",
  "task_started",
  "task_finished",
  "task_failed",
  "schedule_finished",
  "schedule_failed",
  "goal_reached",
  "goal_given_up",
  "provider_unreachable",
  "provider_error",
  "provider_quota_exhausted",
  "provider_rate_limited",
  "provider_connections_failing",
  "connection_restored",
  "resources_low",
  "concurrency_reduced",
  "knowledge_drift",
]);
export const FailureReason = z.enum([
  "dns_failure",
  "connection_refused",
  "network_unreachable",
  "tls_failure",
  "timed_out",
  "connection_dropped",
  "http_status",
  "invalid_response",
  "unknown",
]);
export const NotificationList: z.ZodType<NotificationList> = z.object({
  items: z.array(
    z.lazy(() => Notification)
  ),
  unread_count: z.number().int().gte(0),
  revision: z.number().int().gte(0),
}).strict();
export const ConnectionOutageReport = z.object({
  report_id: z.string().min(36).max(36).uuid(),
  kind: z.enum(["offline", "server_unreachable"]),
  started_at: z.string().max(64).datetime({ offset: true }),
  last_confirmed_at: z.string().max(64).datetime({ offset: true }),
  ended_at: z.string().max(64).datetime({ offset: true }),
  reconnect_attempts: z.number().int().gte(0).lte(2147483647),
  page_reloaded: z.boolean(),
});
export const NotificationPreferences: z.ZodType<NotificationPreferences> =
  z.object({
    revision: z.number().int().gte(0),
    load_state: z.enum(["ok", "defaults", "unreadable"]),
    catalogue: z.array(
      z.object({
        kind: NotificationKind,
        category: z.enum(["needs_you", "tasks_plans", "system_wide"]),
        workspace_overridable: z.boolean(),
        default_notify: z.boolean(),
        default_popup: z.boolean(),
        notify_locked: z.boolean(),
        popup_locked: z.boolean(),
      })
    ),
    global: z.record(z.object({ notify: z.boolean(), popup: z.boolean() })),
    workspaces: z.record(
      z.record(
        z.object({
          notify: z.enum(["inherit", "on", "off"]),
          popup: z.enum(["inherit", "on", "off"]),
        })
      )
    ),
  }).strict();
export const NotificationPreferencesUpdate = z.object({
  base_revision: z.number().int().gte(0),
  replace_unreadable: z.boolean().optional().default(false),
  global: z
    .record(z.object({ notify: z.boolean(), popup: z.boolean() }).partial())
    .optional(),
  workspaces: z
    .record(
      z.record(
        z
          .object({
            notify: z.enum(["inherit", "on", "off"]),
            popup: z.enum(["inherit", "on", "off"]),
          })
          .partial()
      )
    )
    .optional(),
}).strict();
export const NotificationPreferencesConflict: z.ZodType<NotificationPreferencesConflict> =
  z.object({
    error: z.string().min(1),
    code: z.enum(["preferences_changed", "preferences_unreadable"]),
    current: NotificationPreferences.optional(),
  }).strict();
export const WorkspaceDelegationEdge: z.ZodType<WorkspaceDelegationEdge> =
  z.object({
    from_agent: z.string().min(1),
    to_agent: z.string().min(1),
    modes: z.array(z.enum(["direct", "task"])).optional(),
    depth: z.number().int().gte(0).optional(),
  });
export const WorkspaceMemberHeartbeat: z.ZodType<WorkspaceMemberHeartbeat> = z
  .object({
    enabled: z.boolean(),
    interval_minutes: z.number().int().gte(5),
    body: z.string().max(16384),
  })
  .partial();
export const WorkspaceMemberConfig: z.ZodType<WorkspaceMemberConfig> = z
  .object({
    main_session_id: z.string().max(255),
    main_session_error: z.string().min(1),
    heartbeat: WorkspaceMemberHeartbeat,
    hidden_from_sidebar: z.boolean(),
  })
  .partial();
export const Workspace: z.ZodType<Workspace> = z
  .object({
    delegation: z.array(WorkspaceDelegationEdge).optional(),
    revision: ConfigurationRevision.regex(/^[a-f0-9]{64}$/),
    persistence_status: ConfigurationPersistenceStatus.optional(),
    activation_status: ConfigurationActivationStatus.optional(),
    changed_fields: z.array(z.string()).optional(),
    error_stage: z.string().optional(),
    message: z.string().optional(),
    id: z.string(),
    name: z.string().min(1),
    description: z.string().optional(),
    status: z.enum(["active", "archived"]),
    pinned: z.boolean(),
    pin_order: z.number().int(),
    core_team: z.array(z.string()).optional(),
    mounts: z
      .array(
        z.object({
          name: z.string().min(1),
          host_path: z.string().min(1),
          status: z.enum(["ok", "broken"]).optional(),
        })
      )
      .optional(),
    task_count: z.number().int(),
    is_default: z.boolean().optional(),
    setup_pending: z.boolean().optional(),
    created_at: z.string().datetime({ offset: true }),
    updated_at: z.string().datetime({ offset: true }),
    owner: z.string().optional(),
    member_configs: z.record(WorkspaceMemberConfig).optional(),
    admin_main_session_id: z.string().max(255).optional(),
  })
  .passthrough();
export const WorkspaceCreateRequest = z
  .object({
    name: z.string().min(1).max(200),
    description: z.string().max(2000).optional(),
    core_team: z.array(z.string()).optional(),
  })
  .passthrough();
export const WorkspaceUpdateRequest: z.ZodType<WorkspaceUpdateRequest> =
  z.object({
    revision: ConfigurationRevision.regex(/^[a-f0-9]{64}$/),
    delegation: z.array(WorkspaceDelegationEdge).optional(),
    name: z.string().min(1).max(200).optional(),
    description: z.string().max(2000).optional(),
    status: z.enum(["active", "archived"]).optional(),
    pinned: z.boolean().optional(),
    pin_order: z.number().int().optional(),
    core_team: z.array(z.string()).optional(),
    member_configs: z.record(WorkspaceMemberConfig).optional(),
  });
export const MediaLibraryEntry = z.object({
  id: z.string().uuid(),
  workspace_id: z.string().min(1).max(64),
  filename: z.string().min(1).max(256),
  mime: z.string(),
  size: z.number().int().gte(0).lte(104857600),
  sha256: z.string().regex(/^[a-f0-9]{64}$/),
  uploaded_at: z.string().datetime({ offset: true }),
  source: z.enum(["user_upload", "tool_output"]),
  refcount: z.number().int().gte(0).optional(),
  last_refcount_seen_at: z.string().datetime({ offset: true }).optional(),
  library_path: z.string().min(1).optional(),
  status: z.enum(["available", "stranded"]),
}).strict();
export const MediaAttachmentRequest = z.object({
  media_id: z.string().max(36).uuid(),
}).strict();
export const MediaFromLibraryRequest = z.object({
  library_path: z.string().min(1).max(4096),
}).strict();
export const LibraryWorkspaceNode = z.object({
  id: z.string(),
  name: z.string(),
  entry_count: z.number().int().gte(0),
});
export const LibraryTransferRequest = z.object({
  from_workspace_id: z.string(),
  from_path: z.string().min(1),
  to_workspace_id: z.string(),
  to_path: z.string().min(1),
});
export const LibraryEntryMount: z.ZodType<LibraryEntryMount> = z.object({
  name: z.string().min(1),
  host_path: z.string().min(1),
  broad: z.boolean(),
});
export const LibraryEntryView: z.ZodType<LibraryEntryView> = z.object({
  name: z.string().min(1),
  label: z.string().min(1),
  collection_id: z.string().min(1),
  kind: z.string().min(1).optional(),
  source: z.string().min(1).optional(),
});
export const LibraryEntry: z.ZodType<LibraryEntry> = z.object({
  name: z.string().min(1),
  path: z.string().min(1),
  is_dir: z.boolean(),
  is_hidden: z.boolean(),
  size: z.number().int().gte(0),
  modified_at: z.string().datetime({ offset: true }),
  mime: z.string().optional(),
  mount: LibraryEntryMount.optional(),
  is_knowledge_base: z.boolean().optional(),
  is_text_editable: z.boolean(),
  is_view: z.boolean().optional(),
  view: LibraryEntryView.optional(),
  preview_profile: z.enum(["workspace", "mail_restricted"]).optional(),
  chat_copy: z.boolean().optional(),
  preview_scripts_allowed: z.boolean().optional(),
});
export const LibraryContentResponse = z.object({
  path: z.string(),
  content: z.string().optional(),
  size: z.number().int().gte(0),
  is_text: z.boolean(),
  too_large: z.boolean(),
  mime: z.string().optional(),
});
export const LibraryContentRequest = z.object({
  path: z.string().min(1),
  content: z.string().max(10485760),
  expect_version: z.string().min(1),
});
export const LibraryConflictError = z.object({
  error: z.string().min(1),
  code: z.literal("library_version_conflict"),
  path: z.string().min(1),
  expected_version: z.string().optional(),
  actual_version: z.string().optional(),
});
export const LibraryBinaryContentRequest = z.object({
  path: z.string().min(1),
  content_base64: z.string().min(1),
  expect_version: z.string().min(1),
});
export const uploadLibraryFiles_Body = z
  .object({ files: z.array(z.instanceof(File)) })
  .partial()
  .passthrough();
export const LibraryUploadResponse: z.ZodType<LibraryUploadResponse> = z.object(
  { entries: z.array(LibraryEntry) }
);
export const LibraryMkdirRequest = z.object({ path: z.string().min(1) });
export const CreateVaultRequest = z.object({
  name: z.string().min(1),
  parent_rel_path: z.string().optional(),
});
export const LibraryRenameRequest = z.object({
  from: z.string().min(1),
  to: z.string().min(1),
});
export const LibraryPreviewTokenRequest = z.object({
  workspace_id: z.string().min(1),
  path: z.string().min(1),
  scope: z.enum(["file", "bundle"]),
  entry_path: z.string().optional(),
});
export const LibraryPreviewTokenResponse = z.object({
  token: z.string().min(43).max(43),
  url: z.string().min(1),
  expires_at: z.string().datetime({ offset: true }),
  expires_in_seconds: z.number().int().gte(1),
  scope: z.enum(["file", "bundle"]),
  scope_root: z.string().min(1),
  workspace_id: z.string().min(1).optional(),
});
export const LibraryInlineDisposition = z.object({
  path: z.string().min(1),
  extension: z.string(),
  disposition: z.enum(["inline", "attachment"]),
  content_type: z.string().min(1),
  renderer: z.enum([
    "html",
    "pdf",
    "audio",
    "video",
    "image",
    "markdown",
    "text",
    "code",
    "none",
  ]),
  requires_sandbox: z.boolean(),
  reason: z.string().optional(),
});
export const KnowledgeBaseInfo = z.object({
  workspace_id: z.string().min(1),
  root_path: z.string().min(1),
  is_knowledge_base: z.boolean(),
  marker: z.enum(["omnipus_vault", "obsidian", "none"]),
  collection_id: z.string().min(1).optional(),
  display_name: z.string().optional(),
  template_path: z.string().optional(),
  detection_error: z
    .object({
      code: z.enum([
        "marker_unreadable",
        "root_unreadable",
        "root_missing",
        "not_a_directory",
      ]),
      message: z.string().min(1),
    })
    .optional(),
});
export const FileSearchRequest = z.object({
  query: z.string().min(0).max(1024),
  path: z.string().max(4096).optional(),
  regex: z.boolean().optional().default(false),
  match_all_words: z.boolean().optional().default(false),
  case: z
    .enum(["smart", "sensitive", "insensitive"])
    .optional()
    .default("smart"),
  include_hidden: z.boolean().optional().default(false),
  include_globs: z.array(z.string().max(512)).max(32).optional(),
  exclude_globs: z.array(z.string().max(512)).max(32).optional(),
  file_types: z
    .array(
      z.enum([
        "documents",
        "spreadsheets",
        "slides",
        "pdfs",
        "images",
        "code",
        "other",
      ])
    )
    .max(7)
    .nullish(),
  modified_after: z.string().datetime({ offset: true }).nullish(),
  modified_before: z.string().datetime({ offset: true }).nullish(),
  created_after: z.string().datetime({ offset: true }).nullish(),
  created_before: z.string().datetime({ offset: true }).nullish(),
  min_size_bytes: z.number().int().gte(0).nullish(),
  max_size_bytes: z.number().int().gte(0).nullish(),
  context_lines: z.number().int().gte(0).lte(5).optional().default(0),
  limits: z
    .object({
      files: z.number().int().gte(1),
      bytes: z.number().int().gte(1),
      matches: z.number().int().gte(1),
      matches_per_file: z.number().int().gte(1),
      depth: z.number().int().gte(1),
      deadline_ms: z.number().int().gte(50),
      output_bytes: z.number().int().gte(1024),
    })
    .partial()
    .optional(),
});
export const FileSearchHit: z.ZodType<FileSearchHit> = z.object({
  path: z.string(),
  match_kind: z.enum(["name", "content"]),
  match_count: z.number().int().gte(1).optional(),
  is_dir: z.boolean().optional(),
  line: z.number().int().gte(1).optional(),
  excerpt: z.string().max(2048).optional(),
  context_before: z.array(z.string().max(2048)).max(5).optional(),
  context_after: z.array(z.string().max(2048)).max(5).optional(),
  size_bytes: z.number().int().gte(0).optional(),
  modified_at: z.string().datetime({ offset: true }).optional(),
  created_at: z.string().datetime({ offset: true }).optional(),
});
export const FileSearchResponse: z.ZodType<FileSearchResponse> = z.object({
  hits: z.array(FileSearchHit),
  truncated: z.boolean(),
  truncated_reason: z
    .enum([
      "max_files",
      "max_bytes",
      "max_matches",
      "max_depth",
      "deadline",
      "canceled",
      "max_output",
      "root_lost",
    ])
    .optional(),
  truncated_root: z.string().optional(),
  limits_applied: z.object({
    files: z.number().int(),
    bytes: z.number().int(),
    matches: z.number().int(),
    matches_per_file: z.number().int(),
    depth: z.number().int(),
    deadline_ms: z.number().int(),
    output_bytes: z.number().int(),
  }),
  stats: z.object({
    files_visited: z.number().int(),
    bytes_scanned: z.number().int(),
    files_skipped_problems: z.number().int(),
    files_pruned_ignored: z.number().int(),
    files_skipped_per_file_cap: z.number().int(),
    hits_capped_per_file: z.number().int(),
    dirs_visited: z.number().int().optional(),
    files_filtered_glob: z.number().int().optional(),
    files_skipped_binary: z.number().int().optional(),
    ignore_files_unreadable: z.number().int().optional(),
    files_skipped_long_line: z.number().int().optional(),
    files_filtered_type: z.number().int().optional(),
    files_filtered_metadata: z.number().int().optional(),
    files_without_created_date: z.number().int().optional(),
  }),
});
export const VaultSearchRequest = z.object({
  query: z.string().min(1).max(1024),
  collection_id: z.string().min(1),
  limit: z.number().int().gte(1).optional().default(20),
});
export const VaultSearchNoteHit: z.ZodType<VaultSearchNoteHit> = z.object({
  path: z.string().min(1),
  title: z.string(),
  snippet: z.string().optional(),
  excerpt_unavailable: z.boolean().optional(),
});
export const EnumValueDef: z.ZodType<EnumValueDef> = z.object({
  value: z.string().min(1),
  label: z.string().optional(),
  position: z.number().int().gte(0),
  group: z.enum(["open", "done", "cancelled"]).optional(),
});
export const VaultFindCell: z.ZodType<VaultFindCell> = z.object({
  property: z.string().min(1),
  value: z.string(),
  type: z
    .enum([
      "text",
      "enum",
      "relation",
      "date",
      "integer",
      "decimal",
      "person",
      "checkbox",
    ])
    .optional(),
  values: z.array(EnumValueDef).optional(),
  derived: z.boolean().optional(),
  relation: z.boolean().optional(),
  many: z.boolean().optional(),
});
export const VaultSearchRecordHit: z.ZodType<VaultSearchRecordHit> = z.object({
  path: z.string().min(1),
  title: z.string(),
  id: z.string().optional(),
  record_type: z.string().optional(),
  cells: z.array(VaultFindCell),
});
export const VaultSearchViewHit: z.ZodType<VaultSearchViewHit> = z.object({
  view: z.string().min(1),
  label: z.string(),
  kind: z.string().optional(),
  type: z.string().optional(),
});
export const VaultSearchAttachmentHit: z.ZodType<VaultSearchAttachmentHit> =
  z.object({ path: z.string().min(1), name: z.string().min(1) });
export const VaultSearchResponse: z.ZodType<VaultSearchResponse> = z.object({
  collection_id: z.string().min(1),
  complete: z.boolean(),
  complete_reason: z.string().optional(),
  notes: z.array(VaultSearchNoteHit),
  records: z.array(VaultSearchRecordHit),
  views: z.array(VaultSearchViewHit),
  attachments: z.array(VaultSearchAttachmentHit).optional(),
  notes_searched: z.number().int().gte(0).optional(),
  notes_total_known: z.number().int().gte(0).optional(),
  notes_capped_at_limit: z.boolean().optional(),
  statement: z.string().optional(),
  limit_clamped: z.boolean().optional(),
  limit_requested: z.number().int().gte(1).optional(),
});
export const KnowledgeGraphNode: z.ZodType<KnowledgeGraphNode> = z.object({
  path: z.string().min(1),
  title: z.string().optional(),
  exists: z.boolean(),
});
export const KnowledgeGraphEdge: z.ZodType<KnowledgeGraphEdge> = z.object({
  from_path: z.string().min(1),
  to_path: z.string().min(1),
  link_text: z.string().optional(),
  alias: z.string().optional(),
  heading: z.string().optional(),
  heading_found: z.boolean(),
  block: z.string().optional(),
  unresolved_reason: z.enum(["no_match", "outside_root"]).optional(),
  resolution: z.enum([
    "exact_path",
    "unique_basename",
    "shortest_path",
    "lexicographic",
    "unresolved",
  ]),
  ambiguous: z.boolean(),
  candidates: z.array(z.string()).optional(),
  embed: z.boolean().optional(),
});
export const KnowledgeGraphSkip: z.ZodType<KnowledgeGraphSkip> = z.object({
  path: z.string().min(1),
  reason: z.enum([
    "symlink",
    "outside_root",
    "unreadable",
    "not_addressable",
    "node_limit",
    "hop_limit",
  ]),
  detail: z.string().optional(),
});
export const KnowledgeGraphResponse: z.ZodType<KnowledgeGraphResponse> =
  z.object({
    collection_id: z.string().min(1),
    kind: z.enum([
      "links",
      "backlinks",
      "unresolved",
      "orphans",
      "neighbourhood",
    ]),
    source_path: z.string().optional(),
    nodes: z.array(KnowledgeGraphNode),
    edges: z.array(KnowledgeGraphEdge),
    skipped: z.array(KnowledgeGraphSkip),
    truncated: z.boolean(),
    hop_limit_applied: z.number().int().gte(1).optional(),
    node_limit_applied: z.number().int().gte(1).optional(),
  });
export const KnowledgeOutlineHeading: z.ZodType<KnowledgeOutlineHeading> =
  z.object({
    level: z.number().int().gte(1).lte(6),
    text: z.string(),
    slug: z.string().min(1),
    line: z.number().int().gte(1).optional(),
    byte_offset: z.number().int().gte(0).optional(),
  });
export const KnowledgeOutline: z.ZodType<KnowledgeOutline> = z.object({
  path: z.string().min(1),
  is_knowledge_base: z.boolean(),
  collection_id: z.string().min(1).optional(),
  headings: z.array(KnowledgeOutlineHeading),
  frontmatter_malformed: z.boolean().optional(),
});
export const KnowledgeBaseView: z.ZodType<KnowledgeBaseView> = z.object({
  name: z.string().min(1),
  label: z.string().min(1),
  kind: z.string().optional(),
  unservable: z.boolean().optional(),
  unservable_reason: z.string().min(1).optional(),
  source: z.string().min(1).optional(),
});
export const KnowledgeBaseUnloadableView: z.ZodType<KnowledgeBaseUnloadableView> =
  z.object({
    name: z.string().optional(),
    paths: z.array(z.string().min(1)),
    code: z.string().min(1),
    reason: z.string().min(1),
  });
export const KnowledgeBaseViews: z.ZodType<KnowledgeBaseViews> = z.object({
  base_path: z.string().min(1),
  is_knowledge_base: z.boolean(),
  collection_id: z.string().min(1).optional(),
  collection_root: z.string().min(1).optional(),
  source: z.string().min(1).optional(),
  views: z.array(KnowledgeBaseView),
  unloadable_count: z.number().int().gte(0),
  unloadable: z.array(KnowledgeBaseUnloadableView).optional(),
});
export const KnowledgeCollectionViews: z.ZodType<KnowledgeCollectionViews> =
  z.object({
    collection_id: z.string().min(1),
    views: z.array(KnowledgeBaseView),
    unloadable_count: z.number().int().gte(0),
    unloadable: z.array(KnowledgeBaseUnloadableView).optional(),
  });
export const ViewPropertyConfig: z.ZodType<ViewPropertyConfig> = z
  .object({ display_name: z.string().min(1) })
  .partial();
export const ViewResultRefusal: z.ZodType<ViewResultRefusal> = z.object({
  code: z.string().min(1),
  reason: z.string().min(1),
  remedy: z.string(),
});
export const ViewPartAggregate = z.enum(["sum", "avg", "min", "max", "count"]);
export const ViewGroupBy: z.ZodType<ViewGroupBy> = z.object({
  property: z.string().min(1),
  direction: z.enum(["asc", "desc"]).optional(),
});
export const ViewPart: z.ZodType<ViewPart> = z.object({
  part: z.enum([
    "table",
    "list",
    "tiles",
    "columns",
    "calendar",
    "figures",
    "chart",
    "crosstab",
  ]),
  number: z.string().min(1).optional(),
  unit: z.string().min(1).optional(),
  date: z.string().min(1).optional(),
  image: z.string().min(1).optional(),
  choice: z.string().min(1).optional(),
  aggregate: ViewPartAggregate.optional(),
  grouping: z.array(ViewGroupBy).max(2).optional(),
  subtotals: z.record(ViewPartAggregate).optional(),
  properties: z.array(z.string().min(1)).optional(),
});
export const ViewUnitTotal: z.ZodType<ViewUnitTotal> = z.object({
  property: z.string().min(1),
  op: ViewPartAggregate,
  unit: z.string().optional(),
  unit_property: z.string().optional(),
  value: z.string(),
  count: z.number().int(),
});
export const ViewResultGroup: z.ZodType<ViewResultGroup> = z.object({
  key: z.string(),
  absent: z.boolean().optional(),
  count: z.number().int(),
  paths: z.array(z.string()),
  subtotals: z.array(ViewUnitTotal),
  excluded_count: z.number().int().optional(),
  excluded_reason: z.string().optional(),
  excluded_paths: z.array(z.string().min(1)).optional(),
  paths_omitted: z.number().int().gte(1).optional(),
});
export const ViewResultPoint: z.ZodType<ViewResultPoint> = z.object({
  key: z.string(),
  value: z.string(),
  count: z.number().int(),
});
export const ViewResultSeries: z.ZodType<ViewResultSeries> = z.object({
  unit: z.string().optional(),
  points: z.array(ViewResultPoint),
});
export const ViewResultCrosstabCell: z.ZodType<ViewResultCrosstabCell> =
  z.object({
    row: z.string(),
    column: z.string(),
    unit: z.string().optional(),
    value: z.string(),
    count: z.number().int(),
  });
export const ViewResultCrosstab: z.ZodType<ViewResultCrosstab> = z.object({
  row_property: z.string().min(1),
  column_property: z.string().min(1),
  row_keys: z.array(z.string()),
  column_keys: z.array(z.string()),
  cells: z.array(ViewResultCrosstabCell),
  excluded_count: z.number().int().optional(),
  excluded_reason: z.string().optional(),
  excluded_paths: z.array(z.string().min(1)).optional(),
});
export const ViewResultPart: z.ZodType<ViewResultPart> = z.object({
  part: z.enum([
    "table",
    "list",
    "tiles",
    "columns",
    "calendar",
    "figures",
    "chart",
    "crosstab",
  ]),
  source: ViewPart,
  columns: z.array(z.string()).optional(),
  groups: z.array(ViewResultGroup).optional(),
  totals: z.array(ViewUnitTotal).optional(),
  excluded_count: z.number().int().optional(),
  excluded_reason: z.string().optional(),
  unit_property: z.string().optional(),
  excluded_paths: z.array(z.string().min(1)).optional(),
  series: z.array(ViewResultSeries).optional(),
  crosstab: ViewResultCrosstab.optional(),
});
export const VaultFindJoin: z.ZodType<VaultFindJoin> = z.object({
  relation: z.string().min(1),
  target: z.string().min(1),
  cells: z.array(VaultFindCell),
});
export const VaultFindRow: z.ZodType<VaultFindRow> = z.object({
  id: z.string().min(1).optional(),
  path: z.string().min(1),
  title: z.string(),
  collection: z.string().min(1).optional(),
  line: z.number().int().gte(1).optional(),
  status: z.enum(["open", "done"]).optional(),
  text: z.string().optional(),
  cells: z.array(VaultFindCell),
  joins: z.array(VaultFindJoin),
  stale: z.boolean().optional(),
  version_token: z.string().min(1).optional(),
});
export const VaultFindTotal: z.ZodType<VaultFindTotal> = z.object({
  op: z.enum([
    "count",
    "sum",
    "min",
    "max",
    "avg",
    "median",
    "stddev",
    "range",
    "earliest",
    "latest",
    "checked",
    "unchecked",
    "empty",
    "filled",
    "unique",
  ]),
  label: z.string().min(1),
  value: z.string(),
  scope: z.string().min(1),
  unit: z.string().optional(),
  unit_property: z.string().optional(),
  refused: z.boolean().optional(),
});
export const RecordProblem: z.ZodType<RecordProblem> = z.object({
  code: z.enum([
    "missing_schema_version",
    "duplicate_type_declaration",
    "unknown_property",
    "unknown_enum_value",
    "missing_required",
    "arity_violation",
    "enum_violation",
    "type_mismatch",
    "dangling_relation",
    "relation_type_mismatch",
    "cardinality_violation",
    "duplicate_id",
    "integer_not_whole",
    "integer_out_of_range",
    "candidate_cap_exceeded",
    "hop_limit_exceeded",
    "hop_traversal_bound_exceeded",
    "page_size_clamped",
    "scope_truncated",
    "text_search_truncated",
    "text_search_relaxed",
    "frontmatter_malformed",
    "near_unresolved",
    "aggregate_refused",
    "index_unavailable",
    "evaluation_bound_exceeded",
    "unsupported_operator",
    "unsupported_parameter",
    "empty_like_pattern",
    "empty_in_list",
    "literal_type_mismatch",
    "ordering_on_many_property",
    "comparison_undefined",
    "date_format_ambiguous",
    "decimal_scale_exceeded",
    "stale_record",
    "orphan_row",
    "stale_cursor",
    "unknown_view",
    "unknown_record_type",
    "view_part_ineligible",
    "schema_unreadable",
    "schema_invalid_yaml",
    "schema_unsupported_version",
    "schema_missing_type",
    "schema_no_properties",
    "schema_bad_property",
    "schema_unknown_key",
    "schema_load_failed",
  ]),
  reason: z.string().min(1),
  records: z.array(z.string().min(1)),
  property: z.string().min(1).optional(),
  expected: z.string().optional(),
  fix: z.string().optional(),
  permitted: z.array(z.string()).optional(),
  paths: z.array(z.string().min(1)).optional(),
});
export const ViewResult: z.ZodType<ViewResult> = z.object({
  view: z.string().min(1),
  label: z.string(),
  kind: z.string().optional(),
  type: z.string().optional(),
  source: z.string().min(1).optional(),
  property_config: z.record(ViewPropertyConfig).optional(),
  refusal: ViewResultRefusal.optional(),
  parts: z.array(ViewResultPart),
  rows: z.array(VaultFindRow),
  rows_truncated: z.boolean().optional(),
  complete: z.boolean(),
  complete_reason: z.string().optional(),
  aggregates: z.array(VaultFindTotal).optional(),
  problems: z.array(RecordProblem),
});
export const PropertyDef: z.ZodType<PropertyDef> = z.object({
  name: z.string().min(1),
  type: z.enum([
    "text",
    "enum",
    "relation",
    "date",
    "integer",
    "decimal",
    "person",
    "checkbox",
  ]),
  many: z.boolean(),
  required: z.boolean(),
  label: z.string().optional(),
  values: z.array(EnumValueDef).optional(),
  to: z.string().min(1).optional(),
  inverse: z.string().min(1).optional(),
  unit: z.string().optional(),
  unit_property: z.string().min(1).optional(),
  formula: z.string().min(1).optional(),
});
export const RecordType: z.ZodType<RecordType> = z.object({
  schema_version: z.number().int().gte(1),
  type: z.string().min(1),
  label: z.string().optional(),
  identity_prefix: z.string().min(1).optional(),
  properties: z.array(PropertyDef),
  source_path: z.string().optional(),
});
export const RecordSchema: z.ZodType<RecordSchema> = z.object({
  types: z.array(RecordType),
  problems: z.array(RecordProblem),
});
export const RecordRef: z.ZodType<RecordRef> = z.object({
  link: z.string().min(1),
  resolved: z.boolean(),
  id: z.string().min(1).optional(),
  type: z.string().min(1).optional(),
  title: z.string().optional(),
});
export const RecordValue: z.ZodType<RecordValue> = z.object({
  type: z.enum([
    "text",
    "enum",
    "relation",
    "date",
    "integer",
    "decimal",
    "person",
    "checkbox",
  ]),
  text: z.string().optional(),
  enum: z.string().min(1).optional(),
  relation: RecordRef.optional(),
  date: z.string().min(8).max(40).optional(),
  integer: z
    .string()
    .min(1)
    .max(20)
    .regex(/^-?(0|[1-9][0-9]*)$/)
    .optional(),
  decimal: z
    .string()
    .min(1)
    .max(128)
    .regex(/^-?(0|[1-9][0-9]*)(\.[0-9]{1,100})?$/)
    .optional(),
  person: RecordRef.optional(),
  checkbox: z.boolean().optional(),
});
export const RecordPropertyValue: z.ZodType<RecordPropertyValue> = z.object({
  property: z.string().min(1),
  type: z
    .enum([
      "text",
      "enum",
      "relation",
      "date",
      "integer",
      "decimal",
      "person",
      "checkbox",
    ])
    .optional(),
  values: z.array(RecordValue),
});
export const VaultRecord: z.ZodType<VaultRecord> = z.object({
  id: z.string().min(1),
  type: z.string().min(1),
  path: z.string().min(1),
  title: z.string().optional(),
  version_token: z.string().min(1).optional(),
  properties: z.array(RecordPropertyValue),
});
export const RecordWriteRequestCreate =
  z.object({
    mode: z.literal("create"),
    type: z.string().min(1),
    path: z.string().min(1),
    properties: z.array(RecordPropertyValue).min(1),
  }) satisfies z.ZodType<RecordWriteRequestCreate>;
export const RecordWriteRequestUpdate =
  z.object({
    mode: z.literal("update"),
    type: z.string().min(1),
    id: z.string().min(1),
    version_token: z
      .string()
      .min(1)
      .regex(/^v1:(absent|[0-9a-f]{32})$/),
    properties: z.array(RecordPropertyValue).min(1),
  }) satisfies z.ZodType<RecordWriteRequestUpdate>;
export const RecordWriteRequest =
  z.discriminatedUnion("mode", [
    RecordWriteRequestCreate,
    RecordWriteRequestUpdate,
  ]) satisfies z.ZodType<RecordWriteRequest>;
export const KnowledgeConflictError = z.object({
  error: z.string().min(1),
  code: z.literal("knowledge_version_conflict"),
  path: z.string().min(1),
  expected_version: z.string().optional(),
  actual_version: z.string().optional(),
});
export const RelationWriteRequest = z.object({
  id: z.string().min(1),
  version_token: z.string().min(1),
  property: z.string().min(1),
  op: z.enum(["add", "remove", "replace"]),
  targets: z.array(z.string().min(1)),
});
export const RelationWriteResponse: z.ZodType<RelationWriteResponse> = z.object(
  {
    record: VaultRecord,
    changed: z.boolean(),
    stored_targets: z.array(z.string().min(1)),
    warnings: z.array(z.string().min(1)),
  }
);
export const MailReadMetadata: z.ZodType<MailReadMetadata> = z.object({
  source: z.enum(["live", "memory", "encrypted_disk", "none"]),
  last_validated_at: z.string().datetime({ offset: true }).nullable(),
  stale: z.boolean(),
  refresh_needed: z.boolean(),
  notice_code: z.literal("cache_unavailable").nullable(),
  publication_revision: z.string().nullable(),
});
export const MailFolder: z.ZodType<MailFolder> = z.object({
  slug: z.enum(["inbox", "sent", "drafts"]),
  display_name: z.string(),
  total: z.number().int(),
  unread_count: z.number().int().nullable(),
  availability: z.enum(["present", "absent", "unknown"]).optional(),
  uidvalidity: z.number().int().gte(0).lte(4294967295).nullish(),
  mapping_source: z
    .enum(["override", "special_use", "fallback", "saved", "none"])
    .optional(),
  mapping_metadata: MailReadMetadata.optional(),
  count_metadata: MailReadMetadata.optional(),
});
export const MailFolderList: z.ZodType<MailFolderList> = z.object({
  folders: z.array(MailFolder),
  metadata: MailReadMetadata.optional(),
});
export const MailStaleReferenceError = z.object({
  error: z.string(),
  code: z.enum(["stale_cursor", "stale_reference"]),
});
export const MailUnavailableError = z.object({
  error: z.string(),
  code: z.enum(["busy", "backoff"]),
  last_error_class: z
    .enum([
      "timeout",
      "dns",
      "connect_refused",
      "auth_failed",
      "tls",
      "folder_missing",
      "server_error",
    ])
    .optional(),
  next_attempt_at: z.string().datetime({ offset: true }).optional(),
  reason: z
    .enum(["pool_busy", "account_busy", "server_connection_limit", "backoff"])
    .optional(),
});
export const MailMessageSummary: z.ZodType<MailMessageSummary> = z.object({
  message_id: z.string().nullable(),
  uid: z.number().int().gte(0).lte(4294967295),
  uidvalidity: z.number().int().gte(0).lte(4294967295),
  folder: z.enum(["inbox", "sent", "drafts"]),
  subject: z.string(),
  from: z.string(),
  from_name: z.string().nullable(),
  to: z.array(z.string()),
  cc: z.array(z.string()),
  date: z.string().datetime({ offset: true }).nullable(),
  seen: z.boolean(),
  is_draft: z.boolean(),
  is_omnipus_draft: z.boolean(),
  read_by_agent: z.boolean(),
  message_ref: z.string().min(5).optional(),
  has_attachments: z.boolean().optional(),
});
export const MailMessagePage: z.ZodType<MailMessagePage> = z.object({
  messages: z.array(MailMessageSummary),
  truncated: z.boolean(),
  next_before_uid: z.number().int().gte(0).lte(4294967295).nullable(),
  next_cursor: z.string().nullish(),
  has_more: z.boolean().optional(),
  view_limit_reached: z.boolean().optional(),
  metadata: MailReadMetadata.optional(),
});
export const MailAttachment: z.ZodType<MailAttachment> = z.object({
  part_index: z.number().int(),
  filename: z.string(),
  content_type: z.string(),
  size_bytes: z.number().int(),
  reported_size_bytes: z.number().int().gte(0).optional(),
});
export const MailMessage: z.ZodType<MailMessage> = z.object({
  message_id: z.string().nullable(),
  uid: z.number().int().gte(0).lte(4294967295),
  uidvalidity: z.number().int().gte(0).lte(4294967295),
  folder: z.enum(["inbox", "sent", "drafts"]),
  subject: z.string(),
  from: z.string(),
  from_name: z.string().nullable(),
  to: z.array(z.string()),
  cc: z.array(z.string()),
  date: z.string().datetime({ offset: true }).nullable(),
  seen: z.boolean(),
  is_draft: z.boolean(),
  is_omnipus_draft: z.boolean(),
  read_by_agent: z.boolean(),
  reply_to: z.string().nullable(),
  in_reply_to: z.string().nullable(),
  references: z.string().nullable(),
  body_text: z.string(),
  has_html: z.boolean(),
  bcc: z.array(z.string()).nullable(),
  attachments: z.array(MailAttachment),
  message_ref: z.string().min(5).optional(),
  has_attachments: z.boolean().optional(),
  body_markdown: z.string().nullable(),
  markdown_lossy: z.boolean(),
  draft_cleanup_warning: z.string().nullish(),
});
export const MailAttachmentSaveRequest = z.object({
  observer_id: z.string().optional(),
  save_operation_token: z.string().min(1),
});
export const MailAttachmentSaveResponse: z.ZodType<MailAttachmentSaveResponse> =
  z.object({
    saved: z.literal(true),
    workspace_id: z.string(),
    entry: LibraryEntry,
    path: z.string().min(1),
    absolute_path: z.string().min(1),
    size_bytes: z.number().int().gte(0),
    audit_status: z.enum(["recorded", "disabled", "failed"]),
    warning_code: z.literal("audit_write_failed").nullable(),
  });
export const MailReplyContextRequest = z.object({
  mode: z.enum(["reply", "reply_all"]),
});
export const MailReplyContextResponse = z.object({
  to: z.array(z.string()),
  cc: z.array(z.string()),
  bcc: z.array(z.string()),
  subject: z.string(),
  body_markdown: z.string(),
  in_reply_to: z.string().nullable(),
});
export const MailboxNewMailSummary: z.ZodType<MailboxNewMailSummary> = z.object(
  {
    agent_id: z.string(),
    unseen_total: z.number().int(),
    watcher_state: z.enum(["ok", "error", "backoff"]),
    last_error_class: z.string().nullable(),
    last_success_at: z.string().datetime({ offset: true }).nullable(),
    last_seen_uid: z.number().int().gte(0).lte(4294967295).nullable(),
    next_attempt_at: z.string().datetime({ offset: true }).nullable(),
  }
);
export const MailSummaryList: z.ZodType<MailSummaryList> = z.object({
  items: z.array(MailboxNewMailSummary),
});
export const MailAttachmentInput: z.ZodType<MailAttachmentInput> = z.object({
  filename: z.string(),
  content_type: z.string(),
  data_base64: z.string(),
});
export const MailSendRequest: z.ZodType<MailSendRequest> = z.object({
  to: z.array(z.string()).min(1).max(50),
  cc: z.array(z.string()).max(50).optional(),
  bcc: z.array(z.string()).max(50).optional(),
  subject: z.string(),
  body_markdown: z.string(),
  in_reply_to: z.string().nullish(),
  attachments: z.array(MailAttachmentInput).max(10).optional(),
});
export const MailSendResponse = z.object({
  message_id: z.string(),
  sent_saved: z.boolean(),
  save_warning: z.string().nullable(),
  draft_cleanup_warning: z.string().nullable(),
});
export const MailDraftUpdateRequest: z.ZodType<MailDraftUpdateRequest> =
  z.object({
    to: z.array(z.string()).min(1).max(50),
    cc: z.array(z.string()).max(50).optional(),
    bcc: z.array(z.string()).max(50).optional(),
    subject: z.string(),
    body_markdown: z.string(),
    uidvalidity: z.number().int().gte(0).lte(4294967295),
    uid: z.number().int().gte(0).lte(4294967295),
    attachments: z.array(MailAttachmentInput).max(10).optional(),
    keep_attachment_parts: z.array(z.number().int()),
  });
export const MailDraftSendRequest = z.object({
  to: z.array(z.string()).min(1).max(50),
  cc: z.array(z.string()).max(50).optional(),
  bcc: z.array(z.string()).max(50).optional(),
  subject: z.string(),
  body_markdown: z.string(),
  uidvalidity: z.number().int().gte(0).lte(4294967295),
  uid: z.number().int().gte(0).lte(4294967295),
  keep_attachment_parts: z.array(z.number().int()).optional(),
});
export const MailHtmlPreviewTokenRequest = z.object({
  workspace_id: z.string(),
  agent_id: z.string(),
  folder: z.enum(["inbox", "sent", "drafts"]),
  message_ref: z.string().min(5),
  load_remote: z.boolean().optional().default(false),
});
export const MailHtmlPreviewTokenResponse = z.object({
  token: z.string().min(43).max(43),
  expires_in_seconds: z.number().int().gte(1),
});
export const MailAttachmentPreviewRequest = z.object({
  workspace_id: z.string(),
  agent_id: z.string(),
  folder: z.enum(["inbox", "sent", "drafts"]),
  message_ref: z.string().min(5),
  part_index: z.number().int(),
  observer_id: z.string().optional(),
});
export const MailAttachmentContentSource: z.ZodType<MailAttachmentContentSource> =
  z.object({
    byte_url: z.string().min(1),
    isolated_html_url: z.string().nullable(),
    token: z.string().min(1),
    expires_in_seconds: z.number().int().gte(1),
  });
export const MailAttachmentPreviewResponse: z.ZodType<MailAttachmentPreviewResponse> =
  z.object({
    kind: z.literal("mail_attachment"),
    preview_id: z.string().min(1),
    subject: z.string(),
    attachment: MailAttachment,
    text_readable: z.boolean(),
    content_source: MailAttachmentContentSource,
    read_only: z.literal(true),
  });
export const MailSignaturePreviewTokenRequest = z.object({
  signature_html: z.string().min(1).max(16384),
});
export const MailSignaturePreviewTokenResponse = z.object({
  token: z.string().min(43).max(43),
  expires_in_seconds: z.number().int().gte(1),
});
export const WorkspaceDelegation: z.ZodType<WorkspaceDelegation> = z.object({
  revision: ConfigurationRevision.regex(/^[a-f0-9]{64}$/),
  persistence_status: ConfigurationPersistenceStatus.optional(),
  activation_status: ConfigurationActivationStatus.optional(),
  changed_fields: z.array(z.string()).optional(),
  error_stage: z.string().optional(),
  message: z.string().optional(),
  workspace_id: z.string(),
  edges: z.array(WorkspaceDelegationEdge),
  team: z.array(z.string()).optional(),
  default_depth: z.number().int().gte(0),
});
export const WorkspaceDelegationUpdateRequest: z.ZodType<WorkspaceDelegationUpdateRequest> =
  z.object({
    revision: ConfigurationRevision.regex(/^[a-f0-9]{64}$/),
    edges: z.array(WorkspaceDelegationEdge),
  });
export const WorkspaceMountCreateRequest = z.object({
  name: z.string().min(1),
  host_path: z.string().min(1),
});
export const WorkspaceMountCreateResponse = z.object({
  name: z.string().min(1),
  host_path: z.string().min(1),
  status: z.enum(["ok", "broken"]),
  warning: z.string().min(1).optional(),
  skills_count: z.number().int().gte(1).optional(),
  skills_grants_message: z.string().min(1).optional(),
  skills_threshold_warning: z.string().min(1).optional(),
});
export const WorkspaceInstructionsResponse: z.ZodType<WorkspaceInstructionsResponse> =
  z.object({
    content: z.string(),
    revision: ConfigurationRevision.regex(/^[a-f0-9]{64}$/),
  });
export const WorkspaceInstructionsRequest: z.ZodType<WorkspaceInstructionsRequest> =
  z.object({
    content: z.string().max(262144),
    revision: ConfigurationRevision.regex(/^[a-f0-9]{64}$/),
  });
export const Plan: z.ZodType<Plan> = z.object({
  id: z.string(),
  workspace_id: z.string(),
  title: z.string().min(1).max(200),
  objective: z.string().max(2000).optional(),
  description: z.string().max(2000).optional(),
  state: z.enum(["draft", "approved", "running", "done", "failed"]),
  plan_phase: z
    .enum([
      "dispatching",
      "judging",
      "synthesizing",
      "idle",
      "awaiting_supervision",
      "stalled",
    ])
    .optional()
    .default("idle"),
  last_unmet_terminal_signature: z.string().optional(),
  owner_session_id: z.string().optional(),
  failed_reason: z
    .enum([
      "judge_rounds_exhausted",
      "stopped_by_user",
      "idle_expired",
      "dod_unreachable",
      "supervision_unavailable",
    ])
    .optional(),
  supervision: z
    .object({
      wake_at: z.string().datetime({ offset: true }),
      wake_error: z.string(),
      attempts: z.number().int().gte(0),
      correction_rounds: z.number().int().gte(0),
      session_id: z.string(),
    })
    .partial()
    .optional(),
  source_channel: z.string().optional(),
  source_chat_id: z.string().optional(),
  owner_agent_id: z.string(),
  dod: z.array(AcceptanceCriterion).optional(),
  rationale: z.string().max(4000).optional(),
  bounds: z
    .object({
      plan_judge_max_rounds: z.number().int().gte(1),
      idle_expiry_days: z.number().int().gte(1),
      supervision_turn_timeout_seconds: z.number().int().gte(1),
      supervision_max_attempts: z.number().int().gte(1),
    })
    .partial()
    .optional(),
  judge_rounds: z.number().int().gte(0).optional(),
  active_loop: z.boolean().optional(),
  paused_reason: z.string().optional(),
  last_activity_at: z.string().datetime({ offset: true }).optional(),
  progress: z.number().gte(0).lte(1).optional(),
  owner: z.string(),
  created_by: z.string(),
  created_at: z.string().datetime({ offset: true }),
  updated_at: z.string().datetime({ offset: true }),
  approved_at: z.string().datetime({ offset: true }).optional(),
  started_at: z.string().datetime({ offset: true }).optional(),
  completed_at: z.string().datetime({ offset: true }).optional(),
});
export const PlanListResponse: z.ZodType<PlanListResponse> = z.object({
  plans: z.array(Plan),
  total: z.number().int(),
});
export const PlanCreateRequest: z.ZodType<PlanCreateRequest> = z.object({
  workspace_id: z.string(),
  title: z.string().min(1).max(200),
  objective: z.string().max(2000).optional(),
  description: z.string().max(2000).optional(),
  owner_agent_id: z.string().min(1),
  dod: z.array(AcceptanceCriterionInput).optional(),
  rationale: z.string().max(4000).optional(),
  bounds: z
    .object({
      plan_judge_max_rounds: z.number().int().gte(1),
      idle_expiry_days: z.number().int().gte(1),
      supervision_turn_timeout_seconds: z.number().int().gte(1),
      supervision_max_attempts: z.number().int().gte(1),
    })
    .partial()
    .optional(),
});
export const PlanUpdateRequest: z.ZodType<PlanUpdateRequest> = z
  .object({
    title: z.string().min(1).max(200),
    objective: z.string().max(2000),
    description: z.string().max(2000),
    state: z.enum(["draft", "approved", "running", "done", "failed"]),
    owner_agent_id: z.string().min(1),
    dod: z.array(AcceptanceCriterionInput),
    bounds: z
      .object({
        plan_judge_max_rounds: z.number().int().gte(1),
        idle_expiry_days: z.number().int().gte(1),
        supervision_turn_timeout_seconds: z.number().int().gte(1),
        supervision_max_attempts: z.number().int().gte(1),
      })
      .partial(),
  })
  .partial();
export const PlanApproveError = z
  .object({
    error: z.string(),
    task_errors: z.array(
      z.object({ task_id: z.string(), title: z.string(), reason: z.string() })
    ),
  })
  .partial();
export const AgentTokenEntry: z.ZodType<AgentTokenEntry> = z
  .object({
    agent_id: z.string(),
    agent_name: z.string(),
    tokens_in: z.number().int(),
    tokens_out: z.number().int(),
    tokens_total: z.number().int(),
    tokens_cache_read: z.number().int().gte(0).optional(),
    tokens_cache_write: z.number().int().gte(0).optional(),
    cache_hit_ratio: z.number().gte(0).lte(1).nullish(),
    by_model: z.record(ModelTokens).optional(),
  })
  .passthrough();
export const TokenUsageSummary: z.ZodType<TokenUsageSummary> = z
  .object({
    agents: z.array(AgentTokenEntry),
    period_start: z.string().datetime({ offset: true }),
    period_end: z.string().datetime({ offset: true }),
    tokens_cache_read: z.number().int().gte(0).optional(),
    tokens_cache_write: z.number().int().gte(0).optional(),
    by_model: z.record(ModelTokens).optional(),
    by_provider: z.record(ModelTokens).optional(),
    unpriced_tokens: z.number().int().gte(0).optional(),
    subscription_tokens: z.number().int().gte(0).optional(),
    partial: z.boolean().optional(),
    partial_error_count: z.number().int().gte(0).optional(),
  })
  .passthrough();
export const HostFolderEntry: z.ZodType<HostFolderEntry> = z.object({
  name: z.string().min(1),
  path: z.string().min(1),
  mountable: z.boolean(),
  broad: z.boolean().optional(),
  reason: z.string().optional(),
});
export const HostFolderListing: z.ZodType<HostFolderListing> = z.object({
  path: z.string().min(1),
  parent: z.string().optional(),
  entries: z.array(HostFolderEntry),
});
export const CliDetect: z.ZodType<CliDetect> = z.object({
  claude: CliDetectEntry,
  codex: CliDetectEntry,
  opencode: CliDetectEntry,
});
export const CliValidateRequest: z.ZodType<CliValidateRequest> = z.object({
  cli: ExternalCliTool,
  cli_path: z.string().max(4096),
});
export const CliValidateResponse = z.object({
  ok: z.boolean(),
  reason: z.enum([
    "ok",
    "missing-binary",
    "handshake-failed",
    "unauthenticated",
    "unknown-cli",
    "path-not-allowed",
  ]),
  resolved_path: z.string().nullish(),
  version: z.string().nullish(),
  detail: z.string().optional(),
});
export const SecretRequestState = z.object({
  request_id: z.string().min(1).max(128),
  state: z.enum([
    "pending",
    "submitted",
    "cancelled",
    "stopped",
    "interrupted",
    "refused",
    "expired",
  ]),
  reference_names: z.array(z.string().min(1).max(256)).max(8).optional(),
  updated_at: z.string().datetime({ offset: true }),
  program_generation: z.number().int().gte(1).optional(),
});
export const SecretSubmitRequest = z.union([z.unknown(), z.unknown()]);
export const agent: z.ZodType<agent> = z.object({
  workspace_id: z.string().min(1).max(128),
  agent_id: z.string().min(1).max(128),
});
export const SecretNameEntry: z.ZodType<SecretNameEntry> = z.object({
  reference: z.string().min(1).max(256),
  kind: z.enum([
    "provider_key",
    "mcp_env",
    "channel_credential",
    "mailbox_password",
    "agent_private",
    "program",
    "website_login",
    "unbound",
  ]),
  version: z.number().int().gte(1),
  recipient: z.object({
    kind: z.enum([
      "provider_key",
      "mcp_env",
      "channel_credential",
      "mailbox_password",
      "agent_private",
      "program",
      "website_login",
      "website_step",
      "unbound",
    ]),
    lines: z.array(z.string().min(1).max(500)).min(1).max(8),
    program_id: z.string().min(1).max(64).optional(),
  }),
  owner: agent.optional(),
  site: z.string().min(1).max(300).optional(),
  label: z.string().min(1).max(40).optional(),
  username: z.string().min(1).max(200).optional(),
  consumers: z.array(z.string().min(1).max(200)).max(64),
  state: z.enum(["stored", "selected", "superseded"]),
  available_in_channel_turns: z.boolean().optional(),
});
export const SecretOptionsUpdateRequest = z.object({
  available_in_channel_turns: z.boolean(),
});
export const RoomInvitationStatus = z.enum([
  "generating",
  "ready",
  "unavailable",
]);
export const RoomInvitationContext: z.ZodType<RoomInvitationContext> = z.object(
  {
    status: RoomInvitationStatus,
    text: z.string().min(1).max(4096).optional(),
    author_agent_id: z.string().min(1).max(128),
    generated_at: z.string().datetime({ offset: true }).optional(),
    cost_micro_usd: z.number().int().gte(0).optional(),
    cost_unpriced: z.boolean().optional(),
  }
);
export const Room: z.ZodType<Room> = z.object({
  id: z.string().min(1).max(128),
  workspace_id: z.string().min(1).max(128),
  kind: z.enum(["team", "squad", "adhoc"]),
  name: z.string().min(1).max(80),
  members: z.array(z.string().min(1).max(128)),
  muted: z.array(z.string().min(1).max(128)),
  paused: z.boolean(),
  generation: z.number().int().gte(0),
  origin_session_id: z.string().min(1).max(255).optional(),
  read_only_reason: z.string().min(1).max(200).optional(),
  hidden: z.boolean(),
  allocated_cost_micro_usd: z.number().int().gte(0),
  allocated_cost_unpriced: z.boolean(),
  needs_attention: z.boolean(),
  invitation_context_status: RoomInvitationStatus.optional(),
  invitation_context: RoomInvitationContext.optional(),
});
export const RoomCreateRequest = z.object({
  kind: z.enum(["squad", "adhoc"]),
  name: z.string().min(1).max(80).optional(),
  agent_ids: z.array(z.string().min(1).max(128)).min(2).max(256),
  origin_session_id: z.string().min(1).max(255).optional(),
});
export const RoomMembersUpdateRequest = z.object({
  action: z.enum(["add", "remove", "mute", "unmute"]),
  agent_ids: z.array(z.string().min(1).max(128)).min(1).max(256),
});
export const items: z.ZodType<items> = z.object({
  type: z.enum(["image", "audio", "video", "file"]),
  url: z.string().min(1),
  filename: z.string().min(1),
  content_type: z.string().min(1),
  caption: z.string().optional(),
  page_number: z.number().int().gte(1).optional(),
  library_ref: z
    .object({ workspace_id: z.string().min(1), path: z.string().min(1) })
    .optional(),
});
export const RoomHistoryResponse: z.ZodType<RoomHistoryResponse> = z.object({
  entries: z
    .array(
      z.lazy(() => RoomEntry)
    )
    .max(1000),
  has_older: z.boolean(),
  next_before_seq: z.number().int().gte(1).optional(),
}).strict();
export const RoomMessageRequest = z.object({
  client_message_id: z.string().min(1).max(128),
  text: z.string().min(0).max(65536),
  media: z.array(z.string()).max(16).optional(),
  mentions: z.array(z.string().min(1).max(128)).max(256),
});
export const PlantedCookieClearedError = z
  .object({ error: z.string(), code: z.literal("planted_cookie_cleared") })
  .passthrough();
export const KnowledgeMountConflictError = z.object({
  error: z.string().min(1),
  code: z.literal("knowledge_mount_conflict"),
  existing_root_path: z.string().min(1),
  requested_root_path: z.string().min(1),
  existing_collection_id: z.string().optional(),
});
export const RecordFilter: z.ZodType<RecordFilter> = z.object({
  property: z.string().min(1),
  op: z.enum(["eq", "lt", "lte", "gt", "gte", "contains", "is_absent"]),
  values: z.array(RecordValue).optional(),
  negate: z.boolean().optional(),
  include_absent: z.boolean().optional(),
  via: z.array(z.string().min(1)).max(2).optional(),
});
export const RecordSort: z.ZodType<RecordSort> = z.object({
  property: z.string().min(1),
  direction: z.enum(["asc", "desc"]),
});
export const RecordAggregate: z.ZodType<RecordAggregate> = z.object({
  op: z.enum([
    "count",
    "sum",
    "min",
    "max",
    "avg",
    "median",
    "stddev",
    "range",
    "earliest",
    "latest",
    "checked",
    "unchecked",
    "empty",
    "filled",
    "unique",
  ]),
  property: z.string().min(1).optional(),
});
export const RecordQueryRequest: z.ZodType<RecordQueryRequest> = z.object({
  type: z.string().min(1),
  filters: z.array(RecordFilter).optional(),
  group_by: z.array(z.string().min(1)).max(2).optional(),
  sort: z.array(RecordSort).optional(),
  aggregates: z.array(RecordAggregate).optional(),
  select: z.array(z.string().min(1)).optional(),
  limit: z.number().int().gte(1).optional().default(50),
  cursor: z.string().min(1).optional(),
  hops: z.number().int().gte(0).optional().default(0),
});
export const RecordGroupKey: z.ZodType<RecordGroupKey> = z.object({
  property: z.string().min(1),
  absent: z.boolean(),
  value: RecordValue.optional(),
  label: z.string().optional(),
});
export const RecordAggregateResult: z.ZodType<RecordAggregateResult> = z.object(
  {
    op: z.enum([
      "count",
      "sum",
      "min",
      "max",
      "avg",
      "median",
      "stddev",
      "range",
      "earliest",
      "latest",
      "checked",
      "unchecked",
      "empty",
      "filled",
      "unique",
    ]),
    property: z.string().min(1).optional(),
    refused: z.boolean(),
    count: z.number().int().gte(0).optional(),
    value: RecordValue.optional(),
    excluded_records: z.number().int().gte(0).optional(),
  }
);
export const RecordGroup: z.ZodType<RecordGroup> = z.object({
  keys: z.array(RecordGroupKey).min(1).max(2),
  count: z.number().int().gte(0),
  record_ids: z.array(z.string().min(1)),
  aggregates: z.array(RecordAggregateResult).optional(),
});
export const RecordQueryResponse: z.ZodType<RecordQueryResponse> = z.object({
  records: z.array(VaultRecord),
  complete: z.boolean(),
  problems: z.array(RecordProblem),
  refused: z.boolean(),
  groups: z.array(RecordGroup).optional(),
  aggregates: z.array(RecordAggregateResult).optional(),
  limit_applied: z.number().int().gte(1),
  limit_clamped: z.boolean(),
  limit_requested: z.number().int().gte(1).optional(),
  total_matched: z.number().int().gte(0).optional(),
  next_cursor: z.string().min(1).optional(),
});
export const VaultFilterNode: z.ZodType<VaultFilterNode> = z.lazy(() =>
  z
    .object({
      all: z.array(VaultFilterNode).min(1),
      any: z.array(VaultFilterNode).min(1),
      not: VaultFilterNode,
      property: z.string().min(1),
      op: z.enum([
        "=",
        "<>",
        "<",
        "<=",
        ">",
        ">=",
        "LIKE",
        "IN",
        "IS NULL",
        "IS NOT NULL",
      ]),
      value: z.union([
        z.string(),
        z.number(),
        z.boolean(),
        z.array(z.union([z.string(), z.number(), z.boolean()])),
      ]),
      values: z.array(z.string()).min(1),
    })
    .partial()
);
export const ViewDef: z.ZodType<ViewDef> = z.object({
  name: z.string().min(1),
  type: z.string().min(1).optional(),
  label: z.string().optional(),
  filter: VaultFilterNode.optional(),
  grouping: z.array(ViewGroupBy).max(2).optional(),
  sort: z.array(RecordSort).optional(),
  properties: z.array(z.string().min(1)).optional(),
  property_config: z.record(ViewPropertyConfig).optional(),
  layout: z
    .enum(["table", "cards", "board", "calendar", "gallery", "map"])
    .optional(),
  kind: z
    .enum([
      "table",
      "list",
      "tiles",
      "board",
      "calendar",
      "summary",
      "trend",
      "breakdown",
    ])
    .optional(),
  parts: z.array(ViewPart).optional(),
  formulas: z.record(z.string().min(1)).optional(),
  aggregates: z.array(RecordAggregate).optional(),
  limit: z.number().int().gte(1).optional(),
  disabled: z.boolean().optional(),
  source: z.string().optional(),
  untranslated: z.array(z.string().min(1)).optional(),
});
export const VaultFindGroupBy: z.ZodType<VaultFindGroupBy> = z.object({
  property: z.string().min(1),
  direction: z.enum(["asc", "desc", "ascending", "descending"]).optional(),
});
export const VaultFindSort: z.ZodType<VaultFindSort> = z.object({
  property: z.string().min(1),
  direction: z.enum(["asc", "desc", "ascending", "descending"]).optional(),
});
export const VaultFindAggregate: z.ZodType<VaultFindAggregate> = z.object({
  op: z.enum([
    "count",
    "sum",
    "min",
    "max",
    "avg",
    "median",
    "stddev",
    "range",
    "earliest",
    "latest",
    "checked",
    "unchecked",
    "empty",
    "filled",
    "unique",
  ]),
  property: z.string().min(1).optional(),
});
export const VaultFindRequest: z.ZodType<VaultFindRequest> = z
  .object({
    words: z.string().min(1),
    type: z.string().min(1),
    kind: z.enum(["note", "record", "task", "attachment"]),
    filter: VaultFilterNode,
    view: z.string().min(1),
    near: z.string().min(1),
    hops: z.number().int().gte(1).lte(2),
    join: z.array(z.string().min(1)),
    group_by: z.array(VaultFindGroupBy).max(2),
    sort: z.array(VaultFindSort),
    select: z.array(z.string().min(1)),
    aggregate: z.array(VaultFindAggregate),
    explain: z.boolean(),
    limit: z.number().int().gte(1),
    cursor: z.string().min(1),
    detail: z.enum(["minimal", "standard"]),
    collection: z.string().min(1),
  })
  .partial();
export const VaultFindCounts: z.ZodType<VaultFindCounts> = z.object({
  selected: z.number().int().gte(0),
  evaluated: z.number().int().gte(0),
  shown: z.number().int().gte(0),
});
export const VaultIndexState: z.ZodType<VaultIndexState> = z.object({
  returned: z.number().int().gte(0),
  agreeing: z.number().int().gte(0),
  epoch: z.number().int().gte(0).optional(),
});
export const VaultFindSubgroup: z.ZodType<VaultFindSubgroup> = z.object({
  property: z.string().min(1),
  key: z.string(),
  absent: z.boolean().optional(),
  count: z.number().int().gte(0),
  paths: z.array(z.string().min(1)),
});
export const VaultFindGroup: z.ZodType<VaultFindGroup> = z.object({
  property: z.string().min(1),
  key: z.string(),
  absent: z.boolean().optional(),
  count: z.number().int().gte(0),
  paths: z.array(z.string().min(1)),
  subgroups: z.array(VaultFindSubgroup).optional(),
});
export const VaultFindAction: z.ZodType<VaultFindAction> = z.object({
  label: z.string().min(1),
  call: z.string().min(1),
});
export const VaultTermCount: z.ZodType<VaultTermCount> = z.object({
  term: z.string().min(1),
  documents: z.number().int().gte(1),
});
export const VaultFindPlanStep: z.ZodType<VaultFindPlanStep> = z.object({
  stage: z.enum([
    "scope",
    "narrow",
    "retrieve",
    "compare",
    "join",
    "group",
    "sort",
    "aggregate",
    "render",
  ]),
  property: z.string().min(1).optional(),
  source: z
    .enum(["properties_index", "text_index", "go_comparator", "schema", "none"])
    .optional(),
  detail: z.string().min(1),
});
export const VaultFindResponse: z.ZodType<VaultFindResponse> = z.object({
  complete: z.boolean(),
  complete_reason: z.string().optional(),
  refused: z.boolean(),
  counts: VaultFindCounts,
  collection: z.string().min(1).optional(),
  query_echo: z.string(),
  index: VaultIndexState.optional(),
  rows: z.array(VaultFindRow),
  elided: z.number().int().gte(1).optional(),
  elided_summary: z.string().optional(),
  groups: z.array(VaultFindGroup).optional(),
  totals: z.array(VaultFindTotal),
  problems: z.array(RecordProblem),
  next: z.array(VaultFindAction),
  nearest_terms: z.array(VaultTermCount).optional(),
  plan: z.array(VaultFindPlanStep).optional(),
  next_cursor: z.string().min(1).optional(),
  limit_applied: z.number().int().gte(1).optional(),
  limit_clamped: z.boolean().optional(),
  limit_requested: z.number().int().gte(1).optional(),
});
export const ValidationReport: z.ZodType<ValidationReport> = z.object({
  complete: z.boolean(),
  problems: z.array(RecordProblem),
  records_checked: z.number().int().gte(0),
  types_checked: z.number().int().gte(0),
  types: z.array(z.string().min(1)).optional(),
});
export const AgentToolPermission: z.ZodType<AgentToolPermission> = z.object({
  tool: z.string(),
  effective: z.enum(["allow", "ask", "deny"]),
  override: z.enum(["allow", "ask", "deny"]).nullable(),
  description: z.string().max(40).optional(),
});
export const AgentSkillPermission: z.ZodType<AgentSkillPermission> = z.object({
  skill: z.string().min(1),
  effective: z.enum(["allow", "ask", "deny"]),
  override: z.enum(["allow", "ask", "deny"]).nullable(),
});
export const AgentModelChainEntry: z.ZodType<AgentModelChainEntry> = z.object({
  position: z.string().regex(/^(primary|fallback_[1-9][0-9]*)$/),
  model: z.string(),
  provider: z.string().nullable(),
  provider_configured: z.boolean(),
  model_offered: z.boolean().nullable(),
  accepts_images: z.boolean().nullable(),
  effort_options: z.array(z.string()).nullable(),
  warning: z.string().optional(),
});
export const AgentDetail: z.ZodType<AgentDetail> = z.object({
  programs: z.array(z.string().min(1).max(64)).max(32).optional(),
  id: z.string(),
  name: z.string().optional(),
  description: z.string().optional(),
  type: z
    .enum(["core", "system", "Main", "Subagent", "subagent_3p"])
    .optional(),
  locked: z.boolean().optional(),
  model: z.string().optional(),
  provider: z.string().optional(),
  reasoning_effort: z.string().max(32).nullish(),
  fallback_models: z.array(FallbackModel).optional(),
  model_params: AgentModelParams.optional(),
  max_tool_iterations: z.number().int().gte(1).nullish(),
  context_window_override: z.number().int().gte(1).nullish(),
  memory_enabled: z.boolean().optional(),
  voice: z.string().nullish(),
  figure: AgentFigure.optional(),
  role: AgentRole.optional(),
  color: AgentColor.optional(),
  skills: z.array(z.string()).optional(),
  stale_skill_grants: z.array(z.string()).optional(),
  tool_permissions: z.array(AgentToolPermission).optional(),
  skill_permissions: z.array(AgentSkillPermission).optional(),
  stored_overrides: z.record(z.enum(["allow", "ask", "deny"])).optional(),
  connectors: z.array(AgentMCPBinding).optional(),
  soul: z.string().optional(),
  agent_md: z.string().optional(),
  revision: ConfigurationRevision.regex(/^[a-f0-9]{64}$/),
  activation_status: ConfigurationActivationStatus.optional(),
  editable_fields: z.array(AgentFieldDescriptor).optional(),
  executor: ExecutorConfig.optional(),
  runnable: z.boolean().optional(),
  program_warning: z.string().optional(),
  has_main_chat: z.boolean().optional(),
  truncated_fields: z.array(z.string()).optional(),
  absent_fields: z.array(z.string()).optional(),
  model_chain: z.array(AgentModelChainEntry).optional(),
  legacy_fallbacks: z.array(z.string()).optional(),
  skill_grants: z.record(z.string()).optional(),
  stored_skill_overrides: z.record(z.enum(["allow", "ask", "deny"])).optional(),
  subagents: z
    .object({
      allow_agents: z.array(z.string()),
      model: z
        .object({
          primary: z.string(),
          provider: z.string(),
          fallbacks: z.array(z.string()),
        })
        .optional(),
    })
    .optional(),
  created_at: z.string().datetime({ offset: true }).nullish(),
  updated_at: z.string().datetime({ offset: true }).nullish(),
});
export const AgentPreview: z.ZodType<AgentPreview> = z.object({
  preview_of: z.enum(["Main", "Subagent", "subagent_3p"]),
  tool_permissions: z.array(AgentToolPermission).optional(),
  connectors: z.array(AgentMCPBinding).optional(),
  absent_fields: z.array(z.string()).optional(),
  truncated_fields: z.array(z.string()).optional(),
});
export const AgentExecutorSettingsResult = z
  .object({
    env: z.object({
      added: z.array(z.string()),
      replaced: z.array(z.string()),
      removed: z.array(z.string()),
      absent_removed: z.array(z.string()),
    }),
    cli_args: z.object({
      argv: z.array(z.string()),
      dropped_at_run: z.array(
        z.object({ flag: z.string(), reason: z.string() })
      ),
    }),
    runnable: z.boolean(),
    program_warning: z.string(),
  })
  .partial();
export const AgentSession = z
  .object({
    id: z.string(),
    title: z.string(),
    created_at: z.string().datetime({ offset: true }),
    updated_at: z.string().datetime({ offset: true }),
  })
  .passthrough();
export const RateLimitConfig = z
  .object({
    enabled: z.boolean(),
    max_agent_llm_calls_per_hour: z.number().int().gte(0),
    max_agent_tool_calls_per_minute: z.number().int().gte(0),
  })
  .partial()
  .passthrough();
export const PerformanceReloadFailedDetails: z.ZodType<PerformanceReloadFailedDetails> =
  z.object({
    stage: z.enum(["refresh", "reload"]),
    changed_fields: z.array(
      z.enum([
        "max_parallel_agents",
        "goal_max_rounds",
        "goal_reminder_quiet_seconds",
        "goal_stalled_checkin_enabled",
        "goal_stalled_checkin_minutes",
        "max_tool_iterations",
      ])
    ),
    lowered_agents: z.array(MaxToolIterationAgentChange),
  });
export const PerformanceReloadFailedError: z.ZodType<PerformanceReloadFailedError> =
  z.object({
    error: z.string(),
    code: z.string(),
    details: PerformanceReloadFailedDetails,
  });
export const CreateEmailDraftResult = z.object({
  created: z.boolean(),
  message_id: z.string(),
  uid: z.number().int(),
  uidvalidity: z.number().int(),
  chat_link: z.string().nullable(),
  chat_link_reason: z.string().nullable(),
});
export const PackageImportRemovedAgent: z.ZodType<PackageImportRemovedAgent> =
  z.object({
    new_id: z.string(),
    name: z.string(),
    sessions_deleted: z.number().int().gte(0),
    sessions_kept_shared: z.number().int().gte(0),
    tasks_unassigned: z.number().int().gte(0),
    workspaces_updated: z.number().int().gte(0),
    delegation_lines_removed: z.number().int().gte(0),
  });
export const PackageImportUndoneDetails: z.ZodType<PackageImportUndoneDetails> =
  z
    .object({
      staging_id: z.string(),
      removed_with_work: z.array(PackageImportRemovedAgent).optional(),
      leftovers: z.array(z.string()).max(50).optional(),
      leftover_count: z.number().int().gte(0).optional(),
      failed_step: z.string().optional(),
      agent_id: z.string().optional(),
      removed_items: z.array(PackageItemRow).optional(),
      failed_ref: z.string().optional(),
      reason: z.string().optional(),
      deferred: z.boolean().optional(),
    })
    .passthrough();
export const OnboardingStatusResponse = z
  .object({ onboarding_complete: z.boolean() })
  .passthrough();
export const ActivityEventsResponse: z.ZodType<ActivityEventsResponse> =
  z.object({ events: z.array(ActivityEvent), warning: z.string().optional() });
export const SkillDetail = z.object({
  id: z.string(),
  revision: z.string().nullable(),
  state: z.enum(["installed", "deleted"]).optional(),
  name: z.string().optional(),
  description: z.string().optional(),
  shelf: z.enum(["builtin", "registry"]).optional(),
  folder: z.string().optional(),
  files: z
    .object({
      items: z.array(
        z.object({
          path: z.string(),
          size: z.number().int(),
          exec: z.boolean(),
        })
      ),
      total: z.number().int(),
    })
    .optional(),
  metadata: z.record(z.string()).optional(),
  compatibility: z.string().nullish(),
  allowed_tools: z.array(z.string()).optional(),
  needs: z
    .array(
      z.object({
        program: z.string(),
        status: z.enum(["present", "missing"]),
        path: z.string().optional(),
      })
    )
    .optional(),
  last_change: z
    .object({
      at: z.string(),
      actor: z.string(),
      tool: z.string(),
      paths: z.array(z.string()),
      shipped_with: z.string(),
      unknown: z.boolean(),
    })
    .partial()
    .optional(),
  has_local_changes: z.boolean().optional(),
  versions: z
    .object({
      items: z.array(
        z.object({
          id: z.string(),
          kind: z.string(),
          actor: z.string(),
          tool: z.string().optional(),
          at: z.string(),
          paths: z.array(z.string()),
          paths_total: z.number().int(),
        })
      ),
      total: z.number().int(),
      next_before: z.string().nullable(),
    })
    .optional(),
  instructions: z.string().optional(),
  absent_fields: z.array(z.string()).optional(),
  truncated_fields: z.array(z.string()).optional(),
});
export const ChannelConfigureRequest: z.ZodType<ChannelConfigureRequest> = z
  .object({
    instance_id: z.string(),
    identity: ChannelIdentity,
    token: z.string(),
    bot_token: z.string(),
    app_id: z.string(),
    app_secret: z.string(),
    webhook_secret: z.string(),
    imap_host: z.string(),
    imap_port: z.number().int(),
    smtp_host: z.string(),
    smtp_port: z.number().int(),
    username: z.string(),
    password: z.string(),
    allow_from: z.array(z.string()),
  })
  .partial()
  .passthrough();
export const SessionMessageProgress =
  z.object({
    message_id: z.string().min(1),
    session_id: z.string().min(1),
    parent_session_id: z.string().nullish(),
    generation: z.number().int().gte(0).optional(),
    direction: z.literal("child_to_parent"),
    kind: z.literal("progress"),
    depth: z.number().int().gte(0).lte(5),
    created_at: z.string().datetime({ offset: true }),
    sender_identity: z.string().min(1),
    untrusted_origin: z.boolean(),
    text: z.string().max(32768),
    pct: z.number().int().gte(0).lte(100).optional(),
  }) satisfies z.ZodType<SessionMessageProgress>;
export const SessionMessageCheckpoint =
  z.object({
    message_id: z.string().min(1),
    session_id: z.string().min(1),
    parent_session_id: z.string().nullish(),
    generation: z.number().int().gte(0).optional(),
    direction: z.literal("child_to_parent"),
    kind: z.literal("checkpoint"),
    depth: z.number().int().gte(0).lte(5),
    created_at: z.string().datetime({ offset: true }),
    sender_identity: z.string().min(1),
    untrusted_origin: z.boolean(),
    summary: z.string().min(1).max(500),
    result_so_far: z.string().max(32768).optional(),
    commit_ref: z.string().optional(),
  }) satisfies z.ZodType<SessionMessageCheckpoint>;
export const SessionMessageArtifact =
  z.object({
    message_id: z.string().min(1),
    session_id: z.string().min(1),
    parent_session_id: z.string().nullish(),
    generation: z.number().int().gte(0).optional(),
    direction: z.literal("child_to_parent"),
    kind: z.literal("artifact"),
    depth: z.number().int().gte(0).lte(5),
    created_at: z.string().datetime({ offset: true }),
    sender_identity: z.string().min(1),
    untrusted_origin: z.boolean(),
    paths: z.array(z.string()).min(1),
    note: z.string().max(4096).optional(),
  }) satisfies z.ZodType<SessionMessageArtifact>;
export const SessionMessageBlocker = z.object(
  {
    message_id: z.string().min(1),
    session_id: z.string().min(1),
    parent_session_id: z.string().nullish(),
    generation: z.number().int().gte(0).optional(),
    direction: z.literal("child_to_parent"),
    kind: z.literal("blocker"),
    depth: z.number().int().gte(0).lte(5),
    created_at: z.string().datetime({ offset: true }),
    sender_identity: z.string().min(1),
    untrusted_origin: z.boolean(),
    text: z.string().max(32768),
    severity: z.enum(["low", "medium", "high"]),
    correlation_id: z.string().optional(),
  }
) satisfies z.ZodType<SessionMessageBlocker>;
export const SessionMessageQuestion =
  z.object({
    message_id: z.string().min(1),
    session_id: z.string().min(1),
    parent_session_id: z.string().nullish(),
    generation: z.number().int().gte(0).optional(),
    direction: z.literal("child_to_parent"),
    kind: z.literal("question"),
    depth: z.number().int().gte(0).lte(5),
    created_at: z.string().datetime({ offset: true }),
    sender_identity: z.string().min(1),
    untrusted_origin: z.boolean(),
    text: z.string().max(32768),
    correlation_id: z.string().min(1),
  }) satisfies z.ZodType<SessionMessageQuestion>;
export const SessionMessageError = z.object({
  message_id: z.string().min(1),
  session_id: z.string().min(1),
  parent_session_id: z.string().nullish(),
  generation: z.number().int().gte(0).optional(),
  direction: z.literal("child_to_parent"),
  kind: z.literal("error"),
  depth: z.number().int().gte(0).lte(5),
  created_at: z.string().datetime({ offset: true }),
  sender_identity: z.string().min(1),
  untrusted_origin: z.boolean(),
  text: z.string().max(32768),
  fatal: z.boolean(),
}) satisfies z.ZodType<SessionMessageError>;
export const SessionMessageHandback =
  z.object({
    message_id: z.string().min(1),
    session_id: z.string().min(1),
    parent_session_id: z.string().nullish(),
    generation: z.number().int().gte(0).optional(),
    direction: z.literal("child_to_parent"),
    kind: z.literal("handback"),
    depth: z.number().int().gte(0).lte(5),
    created_at: z.string().datetime({ offset: true }),
    sender_identity: z.string().min(1),
    untrusted_origin: z.boolean(),
    result_so_far: z.string().max(50000),
    artifacts: z.array(z.string()),
    open_questions: z.array(z.string()),
    mode: z.enum(["final", "pause"]),
  }) satisfies z.ZodType<SessionMessageHandback>;
export const RevisionEntry: z.ZodType<RevisionEntry> = z.object({
  revision_id: z.string().min(1),
  plan_id: z.string().min(1),
  generation: z.number().int().gte(0),
  verb: z.enum(["append", "supersede", "targeted_retry", "abandon"]),
  falsified_assumption: z.string().min(1).max(2000),
  tail_adds: z.array(
    z.object({
      member_id: z.string().min(1),
      blocked_by: z.array(z.string()).optional(),
    })
  ),
  superseded_member_id: z.string().optional(),
  retried_member_id: z.string().optional(),
  reason: z.string().min(1).max(2000),
  created_at: z.string().datetime({ offset: true }),
});
export const SessionMessageRevisionEntry =
  z.object({
    message_id: z.string().min(1),
    session_id: z.string().min(1),
    parent_session_id: z.string().nullish(),
    generation: z.number().int().gte(0).optional(),
    direction: z.literal("engine"),
    kind: z.literal("revision_entry"),
    depth: z.number().int().gte(0).lte(5),
    created_at: z.string().datetime({ offset: true }),
    sender_identity: z.string().min(1),
    untrusted_origin: z.boolean(),
    revision: RevisionEntry,
  }) satisfies z.ZodType<SessionMessageRevisionEntry>;
export const SessionMessageGoalStatus =
  z.object({
    message_id: z.string().min(1),
    session_id: z.string().min(1),
    parent_session_id: z.string().nullish(),
    generation: z.number().int().gte(0).optional(),
    direction: z.enum(["session_to_ui", "session_to_parent"]),
    kind: z.literal("goal_status"),
    depth: z.number().int().gte(0).lte(5),
    created_at: z.string().datetime({ offset: true }),
    sender_identity: z.string().min(1),
    untrusted_origin: z.boolean(),
    condition: z.enum(["met", "not_met", "waiting_on_user"]),
    evidence: z
      .array(
        z
          .object({ criterion: z.string(), met: z.boolean(), note: z.string() })
          .partial()
      )
      .optional(),
    goal_id: z.string().min(1),
  }) satisfies z.ZodType<SessionMessageGoalStatus>;
export const SessionMessageSteer = z.object({
  message_id: z.string().min(1),
  session_id: z.string().min(1),
  parent_session_id: z.string().nullish(),
  generation: z.number().int().gte(0).optional(),
  direction: z.literal("parent_to_child"),
  kind: z.literal("steer"),
  depth: z.number().int().gte(0).lte(5),
  created_at: z.string().datetime({ offset: true }),
  sender_identity: z.string().min(1),
  untrusted_origin: z.boolean(),
  text: z.string(),
  correlation_id: z.string().optional(),
}) satisfies z.ZodType<SessionMessageSteer>;
export const SessionMessageRespond = z.object(
  {
    message_id: z.string().min(1),
    session_id: z.string().min(1),
    parent_session_id: z.string().nullish(),
    generation: z.number().int().gte(0).optional(),
    direction: z.literal("parent_to_child"),
    kind: z.literal("respond"),
    depth: z.number().int().gte(0).lte(5),
    created_at: z.string().datetime({ offset: true }),
    sender_identity: z.string().min(1),
    untrusted_origin: z.boolean(),
    text: z.string(),
    correlation_id: z.string().min(1),
  }
) satisfies z.ZodType<SessionMessageRespond>;
export const SessionMessage = z.discriminatedUnion(
  "kind",
  [
    SessionMessageProgress,
    SessionMessageCheckpoint,
    SessionMessageArtifact,
    SessionMessageBlocker,
    SessionMessageQuestion,
    SessionMessageError,
    SessionMessageHandback,
    SessionMessageRevisionEntry,
    SessionMessageGoalStatus,
    SessionMessageSteer,
    SessionMessageRespond,
  ]
) satisfies z.ZodType<SessionMessage>;
export const SessionLifecycleRecord: z.ZodType<SessionLifecycleRecord> =
  z.object({
    session_id: z.string().min(1),
    generation: z.number().int().gte(1),
    resumed_from: z.string().nullish(),
    state: z.enum([
      "queued",
      "running",
      "needs_input",
      "stopped",
      "completed",
      "failed",
    ]),
    terminal: z.boolean(),
    owner_scope_kind: z.enum(["parent_session", "plan", "human"]),
    owner_scope_id: z.string().optional(),
    owns_plan_id: z.string().optional(),
    goal_ref: z.string().optional(),
    workspace_id: z.string().min(1),
    agent_id: z.string().min(1),
    is_3p: z.boolean(),
    last_checkpoint_ref: z.string().optional(),
    undelivered_message_ids: z.array(z.string()),
    needs_input: z
      .object({
        correlation_id: z.string().min(1),
        ttl_deadline: z.string().datetime({ offset: true }),
        reconstructable: z.boolean(),
      })
      .optional(),
    failed_reason: z.string().optional(),
    created_at: z.string().datetime({ offset: true }),
    updated_at: z.string().datetime({ offset: true }),
    origin: z
      .object({
        kind: z.enum([
          "delegate",
          "task",
          "chat",
          "channel",
          "main",
          "scheduled",
          "heartbeat",
          "verifier",
          "plan",
          "human",
        ]),
        call_id: z.string().optional(),
        task_id: z.string().optional(),
      })
      .optional(),
    steered_by: z
      .object({
        steering_session_id: z.string(),
        root_session_id: z.string(),
        reporting_target: z
          .object({
            session_id: z.string(),
            channel: z.string(),
            chat_id: z.string(),
          })
          .partial()
          .optional(),
        authorization: z.object({
          mode: z.enum(["direct", "task"]),
          remaining_depth: z.number().int().gte(0),
        }),
        tool_exclusions: z.array(z.string()).optional(),
      })
      .optional(),
    stop: z
      .object({
        at: z.string().datetime({ offset: true }),
        generation: z.number().int().gte(1),
        by: z
          .object({ kind: z.enum(["agent", "human"]), id: z.string() })
          .partial(),
      })
      .optional(),
  });
export const Goal: z.ZodType<Goal> = z.object({
  goal_id: z.string().min(1),
  owner_kind: z.enum(["session", "task"]),
  owner_id: z.string().min(1),
  source: z.enum(["chat_compiled", "task_explicit", "plan_dod"]),
  prompt: z.string().min(1).max(4000),
  definition: z.string().max(4000).optional(),
  criteria: z.array(AcceptanceCriterion),
  dod: z.array(AcceptanceCriterion).min(1),
  max_rounds: z.number().int().gte(1),
  round: z.number().int().gte(0),
  attempts_used: z.number().int().gte(0),
  state: z.enum([
    "defining",
    "active",
    "met",
    "exhausted",
    "expired",
    "cleared",
  ]),
  created_at: z.string().datetime({ offset: true }),
  started_at: z.string().datetime({ offset: true }).optional(),
  last_activity_at: z.string().datetime({ offset: true }),
  active_session_id: z.string().min(1).optional(),
  latest_reason: z.string().optional(),
  terminal_reason: z.string().optional(),
  latest_claim: z
    .object({
      status: z.enum(["met", "blocked", "waiting_on_user"]),
      evidence: z.string().max(4000).optional(),
      claimed_at: z.string().datetime({ offset: true }),
    })
    .optional(),
  latest_verdict: JudgeVerdict.optional(),
  superseded_criteria: z
    .array(
      z.object({
        superseded_at: z.string().datetime({ offset: true }),
        criteria: z.array(AcceptanceCriterion),
        dod: z.array(AcceptanceCriterion),
      })
    )
    .optional(),
  terminal_history: z
    .array(
      z.object({
        state: z.enum(["met", "exhausted", "expired", "cleared"]),
        terminal_reason: z.string().optional(),
        verdict: JudgeVerdict.optional(),
        ended_at: z.string().datetime({ offset: true }),
        attempts_used: z.number().int().gte(0).optional(),
        round: z.number().int().gte(0).optional(),
      })
    )
    .optional(),
  zero_output_pushes: z.number().int().gte(0),
  question_rounds_used: z.number().int().gte(0),
  route_channel: z.string().optional(),
  route_chat_id: z.string().optional(),
});
export const PlanRestartResponse: z.ZodType<PlanRestartResponse> = z.object({
  plan: Plan,
  new_session_id: z.string().min(1),
  generation: z.number().int().gte(0),
  resumed_from: z.string().nullish(),
});
export const DelegateRunAction = z.object({
  action: z.literal("run"),
  target_agent_id: z.string().min(1),
  task: z.string().min(1).max(10000),
  label: z.string().max(100).optional(),
  critical: z.boolean().optional(),
  snapshot: z
    .object({ references: z.array(z.string()), notes: z.string().max(8192) })
    .partial()
    .optional(),
  goal: Goal.optional(),
  isolation: z.object({ repo: z.string().min(1) }).optional(),
}) satisfies z.ZodType<DelegateRunAction>;
export const DelegateStatusAction = z.object({
  action: z.literal("status"),
  session_id: z.string().min(1),
}) satisfies z.ZodType<DelegateStatusAction>;
export const DelegateInboxAction = z.object({
  action: z.literal("inbox"),
  session_id: z.string().min(1),
  since_cursor: z.string().optional(),
  max: z.number().int().gte(1).lte(200).optional(),
}) satisfies z.ZodType<DelegateInboxAction>;
export const DelegateInboxAckAction =
  z.object({
    action: z.literal("inbox_ack"),
    session_id: z.string().min(1),
    message_ids: z.array(z.string()).min(1),
  }) satisfies z.ZodType<DelegateInboxAckAction>;
export const DelegateSteerAction = z.object({
  action: z.literal("steer"),
  session_id: z.string().min(1),
  text: z.string().min(1),
  correlation_id: z.string().optional(),
}) satisfies z.ZodType<DelegateSteerAction>;
export const DelegateRespondAction = z.object(
  {
    action: z.literal("respond"),
    session_id: z.string().min(1),
    text: z.string().min(1),
    correlation_id: z.string().min(1),
  }
) satisfies z.ZodType<DelegateRespondAction>;
export const DelegateStopAllAction = z.object(
  { action: z.literal("stop_all"), session_id: z.string().min(1) }
) satisfies z.ZodType<DelegateStopAllAction>;
export const DelegateClearGoalAction =
  z.object({ action: z.literal("clear_goal"), session_id: z.string().min(1) }) satisfies z.ZodType<DelegateClearGoalAction>;
export const DelegateResumeAction = z.object({
  action: z.literal("resume"),
  session_id: z.string().min(1),
  text: z.string().max(10000).optional(),
}) satisfies z.ZodType<DelegateResumeAction>;
export const DelegateRedirectAction =
  z.object({
    action: z.literal("redirect"),
    session_id: z.string().min(1),
    text: z.string().min(1).max(10000),
  }) satisfies z.ZodType<DelegateRedirectAction>;
export const DelegatePeekAction = z.object({
  action: z.literal("peek"),
  session_id: z.string().min(1),
}) satisfies z.ZodType<DelegatePeekAction>;
export const DelegateActionRequest =
  z.discriminatedUnion("action", [
    DelegateRunAction,
    DelegateStatusAction,
    DelegateInboxAction,
    DelegateInboxAckAction,
    DelegateSteerAction,
    DelegateRespondAction,
    DelegateStopAllAction,
    DelegateClearGoalAction,
    DelegateResumeAction,
    DelegateRedirectAction,
    DelegatePeekAction,
  ]) satisfies z.ZodType<DelegateActionRequest>;
export const DelegateSessionResponse = z.object({
  session_id: z.string().min(1),
  generation: z.number().int().gte(0),
  queue_position: z.number().int().gte(0).optional(),
  resumed_from: z.string().nullish(),
  is_3p: z.boolean(),
  state: z.enum([
    "queued",
    "running",
    "needs_input",
    "stopped",
    "completed",
    "failed",
  ]),
});
export const DelegateStatusResponse: z.ZodType<DelegateStatusResponse> =
  z.object({
    session: SessionLifecycleRecord,
    last_checkpoint: z
      .object({
        summary: z.string(),
        result_so_far: z.string(),
        commit_ref: z.string(),
        created_at: z.string().datetime({ offset: true }),
      })
      .partial()
      .optional(),
    last_progress: z
      .object({
        text: z.string(),
        pct: z.number().int().gte(0).lte(100),
        created_at: z.string().datetime({ offset: true }),
      })
      .partial()
      .optional(),
    unacked_count: z.number().int().gte(0),
    isolation_path: z.string().optional(),
    isolation_branch: z.string().optional(),
    isolation_changed: z.boolean().optional(),
  });
export const DelegateNotDeliveredSummary: z.ZodType<DelegateNotDeliveredSummary> =
  z.object({
    count: z.number().int().gte(1),
    last_reason: z.enum([
      "rate_limited",
      "body_too_large",
      "question_blocker_ceiling",
      "unacked_cap",
    ]),
    last_kind: z.string().min(1),
    last_at: z.string().datetime({ offset: true }),
  });
export const DelegateInboxResponse: z.ZodType<DelegateInboxResponse> = z.object(
  {
    messages: z.array(SessionMessage),
    has_more: z.boolean(),
    next_cursor: z.string().optional(),
    not_delivered: DelegateNotDeliveredSummary.optional(),
  }
);
export const DelegateRespondResponse = z.object({ acknowledged: z.boolean() });
export const DelegatePeekResponse = z.object({
  session_id: z.string().min(1),
  state: z.enum([
    "queued",
    "running",
    "needs_input",
    "stopped",
    "completed",
    "failed",
    "interrupted",
  ]),
  latest_checkpoint_summary: z.string().optional(),
  latest_progress_text: z.string().optional(),
  latest_progress_pct: z.number().int().gte(0).lte(100).optional(),
  isolation_path: z.string().optional(),
  isolation_branch: z.string().optional(),
  isolation_changed: z.boolean().optional(),
});
export const MessageParentProgress = z.object(
  {
    kind: z.literal("progress"),
    message_id: z.string().optional(),
    text: z.string().min(1).max(32768),
    pct: z.number().int().gte(0).lte(100).optional(),
  }
) satisfies z.ZodType<MessageParentProgress>;
export const MessageParentCheckpoint =
  z.object({
    kind: z.literal("checkpoint"),
    message_id: z.string().optional(),
    summary: z.string().min(1).max(500),
    result_so_far: z.string().max(32768).optional(),
    commit_ref: z.string().optional(),
  }) satisfies z.ZodType<MessageParentCheckpoint>;
export const MessageParentArtifact = z.object(
  {
    kind: z.literal("artifact"),
    message_id: z.string().optional(),
    paths: z.array(z.string()).min(1),
    note: z.string().max(4096).optional(),
  }
) satisfies z.ZodType<MessageParentArtifact>;
export const MessageParentBlocker = z.object({
  kind: z.literal("blocker"),
  message_id: z.string().optional(),
  text: z.string().min(1).max(32768),
  severity: z.enum(["low", "medium", "high"]),
}) satisfies z.ZodType<MessageParentBlocker>;
export const MessageParentQuestion = z.object(
  {
    kind: z.literal("question"),
    message_id: z.string().optional(),
    text: z.string().min(1).max(32768),
    correlation_id: z.string().optional(),
  }
) satisfies z.ZodType<MessageParentQuestion>;
export const MessageParentHandback = z.object(
  {
    kind: z.literal("handback"),
    message_id: z.string().optional(),
    result_so_far: z.string().max(50000),
    artifacts: z.array(z.string()).optional(),
    open_questions: z.array(z.string()).optional(),
    mode: z.enum(["final", "pause"]),
  }
) satisfies z.ZodType<MessageParentHandback>;
export const MessageParentRequest =
  z.discriminatedUnion("kind", [
    MessageParentProgress,
    MessageParentCheckpoint,
    MessageParentArtifact,
    MessageParentBlocker,
    MessageParentQuestion,
    MessageParentHandback,
  ]) satisfies z.ZodType<MessageParentRequest>;
export const MessageParentResponse = z.object({
  accepted: z.boolean(),
  message_id: z.string().optional(),
  correlation_id: z.string().optional(),
  error: z.string().optional(),
});

// The SPA imports individual generated schemas for response validation; it does
// not use the generated Zodios client. Mark both client-construction steps pure
// so production bundlers can discard the complete endpoint catalogue (including
// its descriptions) when neither `api` nor `createApiClient` is imported.
const endpoints = /* @__PURE__ */ makeApi([
  {
    method: "get",
    path: "/about",
    alias: "getAbout",
    description: `Returns version, runtime, uptime, PID, and the live preview_enabled flag. The SPA uses preview_enabled to decide whether to surface preview links, which resolve against the main gateway origin at /preview/ (no separate preview listener/port/origin exists — ADR-044).
`,
    requestFormat: "json",
    response: AboutResponse,
    errors: [
      {
        status: 405,
        description: `Method not allowed.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/activity",
    alias: "getActivity",
    description: `Returns up to 50 activity events from the last 24 hours, sorted reverse-chronological.
Includes session_start events from all agent stores and task lifecycle events.
`,
    requestFormat: "json",
    response: z.array(ActivityEvent),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/agents",
    alias: "listAgents",
    description: `Returns all agents from config.json (core + custom). Core agents return empty soul/heartbeat (compiled-in prompts are not exposed). Custom agents return SOUL.md content only (not heartbeat) for efficient list rendering.
`,
    requestFormat: "json",
    response: z.array(Agent),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/agents",
    alias: "createAgent",
    description: `Creates a new custom agent with a server-assigned UUID. Returns HTTP 201. The agent starts in &quot;draft&quot; status (no SOUL.md written yet). Triggers a config reload after successful persistence.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: AgentCreateRequest,
      },
    ],
    response: Agent,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 422,
        description: `Validation failed — semantically invalid input.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/agents/:id",
    alias: "getAgent",
    description: `Returns the full agent configuration including soul and heartbeat. Core (locked) agents return empty soul (compiled-in prompt not exposed). Update (PUT) and delete (DELETE) apply only to the bare /agents/{id} address, with no sub-path. Unknown sub-paths, including undeclared descendants of known ones (a malformed mailboxes address is the exception, below), return 404, never agent detail. Known sub-paths are sessions, activity-runs, runner/test, tools, mailboxes/{workspaceId} and dependencies; a method a sub-path does not serve (OPTIONS preflight aside) returns 405 with an Allow header listing the methods it serves, without updating or deleting the agent. A malformed mailboxes address returns 400 for every method (OPTIONS preflight aside).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: Agent,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/agents/:id",
    alias: "updateAgent",
    description: `Applies changed editable fields with a required revision. Protected or invalid fields and stale revisions reject without writes. Successful saves report live activation separately; partial storage failures report actual state. Update applies only to PUT /agents/{id}, with no sub-path. PUT on a known sub-path that does not serve PUT returns 405 with an Allow header; an unknown sub-path returns 404. Neither refusal updates or deletes the agent.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: AgentUpdateRequest,
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: Agent,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field. Also refused, nothing saved: a tool policy of allow for an always-ask tool — &quot;set_channel_outbound always asks for approval; it can be set to ask or deny, not allow&quot; (channels spec FR-037, T-10 rows 15-16).
`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Revision or inherited global policy changed; no writes occurred.`,
        schema: z.void(),
      },
      {
        status: 422,
        description: `Spec omnipus-system-agent K12, §6.2 (FR-022; landing 1, WU-2): a per-agent tool policy of &#x60;ask&#x60; for Omnipus is refused — &quot;Omnipus takes no per-agent Ask; set Ask globally or use Deny&quot;. &#x60;deny&#x60; is accepted. No writes occurred. To return Omnipus to an always-ask tool such as set_channel_outbound, clear the per-agent entry: inheritance restores always-ask only while the global policy is not deny (with a global deny the tool stays off; channels spec FR-037, T-10 rows 8-9).
`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Storage failed; reports actual saved state.`,
        schema: ConfigurationMutationState,
      },
    ],
  },
  {
    method: "delete",
    path: "/agents/:id",
    alias: "deleteAgent",
    description: `Removes a custom (non-core, non-system) agent from config.json and reloads the live config. Built-in core/system agents (locked) and the &#x60;omnipus-system&#x60; agent CANNOT be deleted (403, code &#x60;agent_locked&#x60;). Deleting an agent removes its entity and applicable SOUL bytes but preserves unrelated files in the agent home. Audited (severity INFO, event &#x60;agent.delete&#x60;). Delete applies only to DELETE /agents/{id}, with no sub-path. DELETE on a known sub-path that does not serve DELETE returns 405 with an Allow header; an unknown sub-path returns 404. Neither refusal updates or deletes the agent.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "revision",
        type: "Query",
        schema: z.string().regex(/^[a-f0-9]{64}$/),
      },
      {
        name: "delete_everything",
        type: "Query",
        schema: z.boolean().optional(),
      },
    ],
    response: ConfigurationMutationState,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Revision or inherited global policy changed; no writes occurred (no body). Or, spec omnipus-system-agent K50 (FR-243; landing 1, WU-20): the agent has dependencies and &#x60;delete_everything&#x60; was not true — nothing was deleted and the body is the full dependency list.
`,
        schema: AgentDependencyList,
      },
      {
        status: 500,
        description: `Storage failed; reports actual saved state.`,
        schema: ConfigurationMutationState,
      },
    ],
  },
  {
    method: "get",
    path: "/agents/:id/activity-runs",
    alias: "listAgentActivityRuns",
    description: `Returns the OPEN task/scheduler runs where the agent is the assignee or one of the run&#x27;s captured recipients (session-core FR-033), newest first. Each run carries its own session id for the Open control. An agent with no open run gets an empty array.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "workspace_id",
        type: "Query",
        schema: z.string().optional(),
      },
    ],
    response: z.array(AgentActivityRun),
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `This sub-path accepts GET only. Any other method returns 405 with response header Allow: GET, except OPTIONS, the browser preflight request, which the gateway answers before the agents handler runs. The agent is not updated or deleted.
`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/agents/:id/dependencies",
    alias: "getAgentDependencies",
    description: `Spec K50, §6.19 (FR-243, FR-244). Landing 1 of the Omnipus system agent spec (omnipus-system-agent-spec.md); handler arrives with WU-20. Connections it answers as main agent, mailboxes, private secrets and rooms per workspace (People rows from landing 2).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "workspace_id",
        type: "Query",
        schema: z.string().min(1).max(128).optional(),
      },
    ],
    response: AgentDependencyList,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `This sub-path accepts GET only. Any other method returns 405 with response header Allow: GET, except OPTIONS, the browser preflight request, which the gateway answers before the agents handler runs. The agent is not updated or deleted.
`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/agents/:id/mailboxes/:workspaceId",
    alias: "getAgentMailbox",
    description: `Returns the mailbox the agent holds in the given workspace. An agent can hold a different mailbox in each workspace it belongs to (different roles, different inboxes). Email is a TOOL surface (read_inbox, search_email, read_message, send_email, reply), not a conversational channel. The mailbox password is never returned; the &#x60;configured&#x60; flag reports whether a password is on file in the credential store.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "workspaceId",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: Mailbox,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Agent not found, or no mailbox configured for the agent in this workspace.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `This address accepts GET, PUT and DELETE only. Any other method returns 405 with response header Allow: GET, PUT, DELETE. The exception is OPTIONS, the browser preflight request, which the gateway answers before the agents handler runs. The agent is not updated or deleted.
`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/agents/:id/mailboxes/:workspaceId",
    alias: "setAgentMailbox",
    description: `Configures the mailbox the agent holds in the given workspace. Every (agent, workspace) pair may have its own mailbox — an agent plays different roles in different workspaces and can have a distinct inbox in each. The password, when present, is routed into the encrypted credential store and persisted only as a reference — it is never written to config.json. Unhandled inbound mail becomes Board tasks in THIS workspace, assigned to the owning agent. The email tools resolve the active workspace from the turn context at execution time — never from a model-supplied parameter.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: MailboxConfigureRequest,
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "workspaceId",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: Mailbox,
    errors: [
      {
        status: 400,
        description: `Missing or invalid required field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Agent not found.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `This address accepts GET, PUT and DELETE only. Any other method returns 405 with response header Allow: GET, PUT, DELETE. The exception is OPTIONS, the browser preflight request, which the gateway answers before the agents handler runs. The agent is not updated or deleted.
`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "delete",
    path: "/agents/:id/mailboxes/:workspaceId",
    alias: "deleteAgentMailbox",
    description: `Removes the mailbox the agent holds in the given workspace from config and deletes its stored password from the credential store. The agent&#x27;s email tools for this workspace are de-registered on the next reload; mailboxes the agent holds in OTHER workspaces are untouched. The response is the truthful removal discrimination (MailboxRemovalResult: removed versus removed_cleanup_pending with an opaque cleanup intent and the separately authorized Retry-cleanup operation, ADR-20261001 &quot;Removal with incomplete cleanup&quot; row): the pair is always disabled and removed from config first — a removed_cleanup_pending outcome never serves residual files — and a failed cache/watcher-state cleanup step is NEVER reported as a completed purge.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "workspaceId",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: MailboxRemovalResult,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Agent not found, or no mailbox configured for the agent in this workspace.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `This address accepts GET, PUT and DELETE only. Any other method returns 405 with response header Allow: GET, PUT, DELETE. The exception is OPTIONS, the browser preflight request, which the gateway answers before the agents handler runs. The agent is not updated or deleted.
`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/agents/:id/runner/test",
    alias: "testAgentRunner",
    description: `Connection/health check for the agent&#x27;s configured external-CLI runner (Spec-4 FR-4.2). Validates the program a person saved in Settings -&gt; Third-party agents, checked as at real dispatch, runs and is authenticated WITHOUT running real work (no tokens spent). With no saved program, or one that fails the checks, nothing is started and the response is ok false, reason missing-binary, message the text a run would be refused with; a program on $PATH or a stored cli_path is never used. Returns distinct reasons for missing-binary vs unauthenticated. Fails with reason &quot;not-external-cli&quot; when the agent&#x27;s executor is native/remote-a2a (no runner to test).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: RunnerTestResponse,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `This sub-path accepts POST only. Any other method returns 405 with response header Allow: POST, except OPTIONS, the browser preflight request, which the gateway answers before the agents handler runs. The agent is not updated or deleted.
`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/agents/:id/sessions",
    alias: "listAgentSessions",
    description: `Returns all sessions owned by the specified agent. Returns an empty array when the agent has no session store.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: z.array(Session),
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `This sub-path accepts GET only. Any other method returns 405 with response header Allow: GET, except OPTIONS, the browser preflight request, which the gateway answers before the agents handler runs. The agent is not updated or deleted.
`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/agents/:id/tools",
    alias: "getAgentTools",
    description: `Returns the agent&#x27;s current tool policy configuration (AgentToolsCfg) plus the effective per-tool policy after fence application. Used by the Tools &amp; Permissions panel in the Agent Profile UI.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: AgentToolsResponse,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `This sub-path accepts GET and PUT only. Any other method returns 405 with response header Allow: GET, PUT. The exception is OPTIONS, the browser preflight request, which the gateway answers before the agents handler runs. The agent is not updated or deleted.
`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/agents/:id/tools",
    alias: "updateAgentTools",
    description: `Replaces capability settings with explicit sparse override intent and a required revision. Ordinary built-ins are editable; hidden capabilities remain fixed. Reports persistence and live activation separately.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: AgentToolsUpdateRequest,
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: AgentToolsResponse,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field. Also refused, nothing saved: a tool policy of allow for an always-ask tool — &quot;set_channel_outbound always asks for approval; it can be set to ask or deny, not allow&quot; (channels spec FR-037, T-10 rows 15-16).
`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `This sub-path accepts GET and PUT only. Any other method returns 405 with response header Allow: GET, PUT. The exception is OPTIONS, the browser preflight request, which the gateway answers before the agents handler runs. The agent is not updated or deleted.
`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Revision or inherited global policy changed; no writes occurred.`,
        schema: z.void(),
      },
      {
        status: 422,
        description: `Spec omnipus-system-agent K13, §6.2 (FR-022; landing 1, WU-2): a per-agent tool policy of &#x60;ask&#x60; for Omnipus is refused — &quot;Omnipus takes no per-agent Ask; set Ask globally or use Deny&quot;. &#x60;deny&#x60; is accepted. No writes occurred. To return Omnipus to an always-ask tool such as set_channel_outbound, clear the per-agent entry: inheritance restores always-ask only while the global policy is not deny (with a global deny the tool stays off; channels spec FR-037, T-10 rows 8-9).
`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Storage failed; reports actual saved state.`,
        schema: ConfigurationMutationState,
      },
    ],
  },
  {
    method: "get",
    path: "/agents/executor-defaults",
    alias: "listExecutorDefaults",
    description: `Static reference data: for each supported subagent_3p external CLI (claude-code, codex, opencode), the ordered list of arguments the driver automatically applies when spawning it (ADR-032), plus a note on how the prompt itself is delivered. Read-only and not agent-scoped — used by the Agent Profile UI so operators see the REAL, currently-in-effect flags instead of static placeholder ghost-text before adding their own executor.cli_args. Sourced directly from pkg/agent/runner/driver_{claude,codex,opencode}.go and kept byte-accurate to that code. Superseded by POST /agents/executor-preview, which computes real per-agent argv instead of this hand-maintained static description — do not extend this endpoint further; new callers should use executor-preview.
`,
    requestFormat: "json",
    response: z.array(ExecutorDefaults),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/agents/executor-preview",
    alias: "postAgentsExecutorPreview",
    description: `Stateless, agent-agnostic: computes the REAL argv each driver would build for the given cli/model/cli_args/max_tool_iterations by calling the same buildArgs() logic used at real dispatch time (pkg/agent/runner/driver_{claude,codex,opencode}.go), not a hand-maintained description like GET /agents/executor-defaults. Any cli_args token the run filter (argsafety.go: the safety filter plus any model option) would strip, and a model option in the saved standard parameters when the worker&#x27;s own model is passed, is excluded from the previewed argv and reported in dropped_args instead of being silently dropped, so the operator sees it before saving. Needs no existing agent id — mirrors POST /system/cli-validate&#x27;s stateless, body-driven shape; the web app uses it for the command preview on an existing external worker&#x27;s Runtime tab. No subprocess is spawned. The program is the path a person saved in Settings -&gt; Third-party agents: with none saved, or one that fails the program checks, the route refuses with 400 and the text a run would be refused with, never falling back to a program on $PATH. The argv ends with the person&#x27;s saved standard parameters, as a real run&#x27;s does.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: ExecutorCommandPreviewRequest,
      },
    ],
    response: ExecutorCommandPreviewResponse,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/agents/executor-smoke-test",
    alias: "postAgentsExecutorSmokeTest",
    description: `Runs a real, bounded test turn (a trivial arithmetic prompt) through the SAME driver.Run() dispatch path a genuine subagent_3p delegation uses, in the selected agent&#x27;s resolved home folder, using its workspace&#x27;s project-work folder instead when workspace lookup and folder preparation succeed, or in a disposable scratch folder when no saved agent is identified — not the zero-token POST /agents/{id}/runner/test (binary-present → version handshake → credential-file-presence only). This spawns a real, authenticated subprocess and costs real model usage, bounded by a short timeout and a small turn cap. An explicit operator action only — never triggered automatically. Applies its own dedicated, more conservative rate limiter and per-caller in-flight cap, mirroring the pattern POST /system/cli-validate uses but independently tuned since this endpoint spends real tokens and holds a real subprocess (5/min and 1 concurrent run per caller, vs. cli-validate&#x27;s 20/min and 2), and emits one audit event {cli, resolved binary, ok} per call. The run applies the person&#x27;s saved standard parameters; the audit event then adds them, through the sensitive-data filter while tools.filter_sensitive_data is on, with the preset-use note. The program is the path a person saved in Settings -&gt; Third-party agents, checked as at real dispatch: with none saved, or one that fails the checks, nothing is spawned and the body is ok false with the text a run would be refused with, never falling back to a program on $PATH. Body-driven; needs no existing agent id. In the web app, Send a test message is on an existing external worker&#x27;s Runtime tab.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: ExecutorSmokeTestRequest,
      },
    ],
    response: ExecutorSmokeTestResponse,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/audit-log",
    alias: "getAuditLog",
    description: `Returns the last 100 audit log entries in reverse-chronological order (read from ~/.omnipus/system/audit.jsonl) wrapped with the HMAC tamper-evident chain-verification result (chain_status). entries is an empty array when no entries exist.
`,
    requestFormat: "json",
    response: AuditLogResponse,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/auth/browser-sessions",
    alias: "listBrowserSessions",
    description: `Every live browser sign-in of the caller&#x27;s account, the current one first (C-1). Behind withAuth and RequirePersonSession: CLI token, dev bypass and the legacy env token get 403 person_session_required. A session cookie on a cross-site subresource request is ignored (401). No rate limiter.
`,
    requestFormat: "json",
    response: BrowserSessionList,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "delete",
    path: "/auth/browser-sessions/:id",
    alias: "endBrowserSession",
    description: `Ends another browser&#x27;s sign-in of the caller&#x27;s account. 404 browser_session_not_found with body exactly {&quot;error&quot;:&quot;no signed-in browser with this id&quot;,&quot;code&quot;:&quot;browser_session_not_found&quot;} for an unknown, malformed, removed or expired id (one fixed body). 409 browser_session_is_current with body exactly {&quot;error&quot;:&quot;this is the browser you are using; use sign out instead&quot;,&quot;code&quot;:&quot;browser_session_is_current&quot;} for the caller&#x27;s own sign-in (use POST /auth/logout). A cookie-authenticated call needs the double-submit X-CSRF-Token (403 otherwise). When the removal could not be saved, the sign-in is still ended and refused and the answer is an uncoded 500 with body exactly {&quot;error&quot;:&quot;Signed out, but the change could not be saved&quot;}.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: z.void(),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Conflict — e.g. resource already exists.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/auth/browser-sessions/sign-out-others",
    alias: "signOutOtherBrowsers",
    description: `Needs a browser sign-in: a bearer-authenticated request (also one that carries a cookie) answers 409 browser_session_required with body exactly {&quot;error&quot;:&quot;only a signed-in browser can sign out other browsers&quot;,&quot;code&quot;:&quot;browser_session_required&quot;}. A cookie-authenticated call needs the double-submit X-CSRF-Token (403 otherwise). When the removals could not be saved, the sign-ins are still ended and refused and the answer is an uncoded 500 with body exactly {&quot;error&quot;:&quot;Signed out, but the change could not be saved&quot;}.
`,
    requestFormat: "json",
    response: z.object({ ended: z.number().int().gte(0).lte(9) }),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Conflict — e.g. resource already exists.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/auth/change-password",
    alias: "changePassword",
    description: `Local-mode self-service password change (core edition; ADR-0010 WP2 auth-mode seam). Requires the current password for verification; a wrong current password answers 401 and changes nothing. On success every browser sign-in of the account ends (its requests, live connections and preview links stop working) and every app token ends (#1096 FR-083). Requires authentication. Not registered at all in platform mode.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: ChangePasswordRequest,
      },
    ],
    response: OperationResult,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/auth/login",
    alias: "login",
    description: `Local-mode sign-in (core edition; ADR-0010 WP2 auth-mode seam). Validates credentials against the bcrypt hashes in config.json. On success, issues an HttpOnly session cookie (omnipus-session) and a __Host-csrf cookie; no bearer token is returned or stored (issue #2229). CSRF-exempt (cookie cannot pre-exist before login). Rate-limited: 5 failures per IP+username per 15 minutes → 429. Not registered at all in platform mode (desktop, hosted) — see /auth/platform/start.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: LoginRequest,
      },
    ],
    response: LoginResponse,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/auth/logout",
    alias: "logout",
    description: `Ends only this browser&#x27;s sign-in (#1096, founder Q2 A): its requests, live connections and the preview links it opened stop working, and the omnipus-session and CSRF cookies are cleared. Other browsers stay signed in. A presented bearer token is revoked as before. Requires authentication. When this browser&#x27;s removal could not be saved, the answer is an uncoded 500 with body exactly {&quot;error&quot;:&quot;Signed out, but the change could not be saved&quot;}; the cookies are still cleared and the sign-in is still refused.
`,
    requestFormat: "json",
    response: z.void(),
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/auth/platform/claim",
    alias: "claimPlatformAuth",
    description: `Exists because the browser&#x27;s cookie jar is not the application&#x27;s. On desktop the sign-in page opens in the user&#x27;s REAL browser (RFC 8252 §8.12), so the Set-Cookie written by /auth/callback lands there and the Electron renderer never sees it — without this route the app would poll /auth/session forever behind a browser tab that says &quot;You&#x27;re signed in&quot;. A successful callback records the session it minted for 60 seconds, once, under a key derived from the state; presenting that state here issues the SAME omnipus-session and CSRF cookies on THIS response, making the caller the signed-in client. Delete-on-lookup, so a second claim cannot succeed. Unauthenticated by necessity (the caller is claiming the session it does not have), rate-limited on its own bucket, and NOT CSRF-exempt — /auth/platform/start seeded the CSRF cookie already. An unknown state, an expired entry and an already-collected one are one indistinguishable 404: a caller must not learn which.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: z.object({ state: z.string().min(1) }),
      },
    ],
    response: z.object({ username: z.string().min(1) }),
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Nothing is waiting to be collected — unknown, expired or already claimed, deliberately not distinguished.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/auth/platform/start",
    alias: "startPlatformAuth",
    description: `Mints a PKCE verifier (S256) and a single-use, 10-minute state, then returns the platform&#x27;s authorization URL for the SPA to open in the SYSTEM browser (RFC 8252 §8.12 — never an embedded web view). The verifier never leaves the gateway. The redirect_uri is this gateway&#x27;s own loopback address, http://127.0.0.1:&lt;port&gt;/auth/callback, which needs no OS URL-scheme registration an unsigned desktop build cannot reliably claim (ADR-0008, &#x27;The return trip is loopback&#x27;). CSRF-exempt and unauthenticated — it is the route a signed-out user reaches first — and it seeds the __Host-csrf cookie on success. Answers 503 when security.platform_auth.issuer is unset: there is no local password to fall back to.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: PlatformAuthStartRequest,
      },
    ],
    response: PlatformAuthStartResponse,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Platform sign-in is not configured on this instance.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/auth/reauth",
    alias: "reAuth",
    description: `Local-mode consent primitive (core edition; FR-12.2; ADR-0010 WP2 auth-mode seam). Re-verifies the authenticated user&#x27;s one password and mints a short-lived consent token the SPA replays in the X-Reauth-Token header on the immediately-following sensitive request (e.g. configuring an integration provider). This is NOT the dev-mode bypass guard (RequireNotBypass returns 503 in dev mode and is unrelated). Requires authentication. Rate-limited. Not registered at all in platform mode, where the signed-in session itself is the guard.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: z.object({ password: z.string().min(1).max(72) }),
      },
    ],
    response: ReAuthResponse,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/auth/session",
    alias: "getAuthSession",
    description: `Resolves the omnipus-session cookie and returns the account it belongs to, or 401 when there is none. Deliberately the thinnest possible answer: it performs no side effects, so both the sign-in screen (waiting for the browser half to finish) and the desktop shell (waiting to raise its window) can poll it about once a second without consequence. Rate-limited: 120 requests per IP per minute.
`,
    requestFormat: "json",
    response: z.object({ username: z.string().min(1) }),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/auth/validate",
    alias: "validateToken",
    description: `Returns the authenticated user&#x27;s username when the token is valid. Rate-limited: 30 requests per IP per minute.
`,
    requestFormat: "json",
    response: z.object({ username: z.string() }).passthrough(),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/browser/inspect",
    alias: "browserInspect",
    description: `Best-effort resolution of the element at a device-pixel point in the agent&#x27;s live browser tab, so the SPA can attach the element&#x27;s text/HTML as context when a user annotates a spot in the Live Browser panel. Requires authentication. Returns ok&#x3D;false (with a reason) when the element can&#x27;t be resolved (cross-origin frame, detached node, timeout); the SPA then falls back to the cropped-image annotation alone.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: BrowserInspectRequest,
      },
    ],
    response: BrowserInspectResponse,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/channels",
    alias: "listChannels",
    description: `Returns the full list of communication channels with their ID, name, transport, enabled state, and description. webchat is always enabled.
`,
    requestFormat: "json",
    response: z.array(ChannelEntry),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/channels",
    alias: "createChannelInstance",
    description: `Creates a new channel instance with key &quot;&lt;type&gt;.&lt;slug&gt;&quot; (ADR-029 FR-017). The instance starts disabled (enabled: false). Returns 409 if the instance key already exists, 400 if the type is unknown or the slug is malformed.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: ChannelCreateRequest,
      },
    ],
    response: ChannelCreateResponse,
    errors: [
      {
        status: 400,
        description: `Unknown channel type or malformed slug.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Instance key already exists.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Config write failure.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/channels/:id",
    alias: "getChannelConfig",
    description: `Returns the channel&#x27;s config with credential fields redacted (replaced with &quot;[configured]&quot; if set).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: z.object({}).partial().passthrough(),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Channel ID not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "delete",
    path: "/channels/:id",
    alias: "deleteChannelInstance",
    description: `Deletes a channel instance: removes its config entry, credential refs, any stale channel-wildcard binding, and its per-instance state directory (e.g. WhatsApp store). Returns 404 for unknown instances and 400 for malformed ids. Bare-type keys (e.g. &quot;telegram&quot;) can be deleted; &quot;webchat&quot; is a built-in and cannot be deleted.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string().regex(/^[a-z0-9-]+(\.[a-z0-9-]+)?$/),
      },
    ],
    response: z.void(),
    errors: [
      {
        status: 400,
        description: `Malformed channel id.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Instance not found.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Config write failure.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/channels/:id/configure",
    alias: "configureChannel",
    description: `Merges request body fields into the channel&#x27;s config section. Fields absent from the request body are not touched (merge, not replace). The &quot;enabled&quot; field is reserved and ignored if sent. &#x60;outbound&#x60;, &#x60;workspace_id&#x60; and &#x60;identity&#x60; cannot be set here, in any letter case: 400 (the outbound setting is changed only with PUT /api/v1/channels/{id}/outbound; the binding only with the routing route). &#x60;apply_outcome&#x60;, &#x60;apply_reason&#x60; and &#x60;apply_note&#x60; are stripped from the body. When the save changes an access field or stores a credential, or the connection is not current, the one connection is restarted and the response reports the outcome in &#x60;apply_outcome&#x60; (channels spec T-6, FR-050). Returns the updated config with credential fields redacted.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        description: `Channel-specific configuration fields to merge. Structure varies by channel type.
`,
        type: "Body",
        schema: z.object({}).partial().passthrough(),
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: z
      .object({
        apply_outcome: z.enum([
          "applied",
          "applied_not_running",
          "unconfirmed",
          "failed",
          "no_reload_needed",
        ]),
        apply_reason: z.string().optional(),
        apply_note: z.string().optional(),
      })
      .passthrough(),
    errors: [
      {
        status: 400,
        description: `Invalid JSON body, or a field that cannot be set here. Texts: &quot;outbound cannot be set via configure; use PUT /api/v1/channels/{id}/outbound&quot;; the existing workspace_id and identity refusals (set the binding with PUT /api/v1/channels/{id}/routing). Matched in any spelling encoding/json would bind to those fields. Nothing was changed.
`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Channel ID not found.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `The save did not complete; code says what durably changed: could_not_save (nothing), credential_saved_not_saved (a credential of this request was stored, the configuration was not), or saved_not_refreshed (the file was written, the running configuration was not refreshed and the connection was not restarted).
`,
        schema: ChannelConfigureError,
      },
      {
        status: 503,
        description: `dev_mode_bypass is active (RequireNotBypass guard).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/channels/:id/disable",
    alias: "disableChannel",
    description: `Sets the channel&#x27;s enabled flag to false in config.`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: ChannelEnabledResponse,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Channel ID not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/channels/:id/enable",
    alias: "enableChannel",
    description: `Sets the channel&#x27;s enabled flag to true in config. An absent body or {} is an ordinary enable that grants no chat ownership. A pairing_retry body is an explicit chat Retry of a WhatsApp QR pairing (spec omnipus-system-agent FR-081 / K10, BDD-8.8): the caller must own the session and the request/session pair must be the channel&#x27;s recorded pairing owner; the next pairing attempt is claimed for that chat before the channel is enabled. A refused Retry enables nothing and changes no ownership; a disable that already succeeded is not rolled back, so the channel stays disabled.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: ChannelEnableRequest.optional(),
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: ChannelEnabledResponse,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Channel ID not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `code pairing_retry_conflict: this chat can no longer retry this pairing (missing, stale or mismatched ownership, or a competing attempt). Nothing was enabled and no ownership changed. code pairing_in_progress: an ordinary enable of a WhatsApp connector while another of its pairings is starting, running or stopping. Nothing was changed.
`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `The enable could not be completed. The error text says which state is saved: the configuration could not be saved or reloaded; the connection is enabled but its restart could not be confirmed yet (a Retry&#x27;s pairing keeps its chat and can still start); or the connection is enabled but its reserved pairing was cancelled before it started (nothing else starts). Never a refusal before effects, which is 404 or 409.
`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Service unavailable — e.g. credential store locked.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/channels/:id/outbound",
    alias: "getChannelOutbound",
    description: `Returns whether the agent bound to this connection may start messages and to whom, the live revision token, whether the connection is running and whether its platform can start messages (channels spec FR-021). Read from one live configuration snapshot.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string().regex(/^[a-z0-9-]+(\.[a-z0-9-]+)?$/),
      },
    ],
    response: ChannelOutboundRead,
    errors: [
      {
        status: 400,
        description: `Malformed channel id.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Unknown channel type.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/channels/:id/outbound",
    alias: "setChannelOutbound",
    description: `Replaces the connection&#x27;s outbound policy and target list (channels spec FR-020, FR-022). Targets are canonicalized and de-duplicated; added Discord targets are looked up through the running connection outside the settings lock, each call bounded by a 5-second deadline that covers the rate-limit wait. The revision is re-checked under the settings lock before saving. A permission-extending write needs the saved and running configurations of the connection to correspond; switching to reply_only or removing targets always works, in any connection state. This is the only way to change the setting; every other save path keeps it as stored. Admin only.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: ChannelOutboundUpdateRequest,
      },
      {
        name: "id",
        type: "Path",
        schema: z.string().regex(/^[a-z0-9-]+(\.[a-z0-9-]+)?$/),
      },
    ],
    response: ChannelOutboundWriteResponse,
    errors: [
      {
        status: 400,
        description: `invalid_targets (per-target errors in target_errors) or too_many_targets (more than 20 after de-duplication). Nothing was saved.
`,
        schema: ChannelOutboundRejection,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Unknown channel.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `stale_revision (the setting changed since it was read; reload and retry), connect_first (adding a Discord target needs the connection running), or saved_live_mismatch (the saved and running configurations differ because an earlier change did not finish applying; a permission-extending write waits until they correspond again). Nothing was saved.
`,
        schema: ChannelOutboundRejection,
      },
      {
        status: 422,
        description: `platform_cannot_start (&quot;starting messages is not supported yet on &lt;Platform&gt;&quot;) or platform_cannot_message_people (&quot;this platform can only answer, not start a direct message&quot;). Nothing was saved.
`,
        schema: ChannelOutboundRejection,
      },
      {
        status: 500,
        description: `&quot;could not save the setting; nothing was changed&quot; — the failure happened before the file was written (no credential is involved on this route).
`,
        schema: ErrorResponse,
      },
      {
        status: 502,
        description: `lookup_unavailable: Discord could not be reached or timed out while checking an added target, including a rate-limit wait past the deadline. Nothing was saved; try again.
`,
        schema: ChannelOutboundRejection,
      },
      {
        status: 503,
        description: `dev_mode_bypass is active (RequireNotBypass guard).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/channels/:id/programs",
    alias: "getChannelPrograms",
    description: `Spec cli-credentials FR-009 (S1). Signed-in person&#x27;s browser session only. Absent setting reads &#x60;allowed: false&#x60;.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: ChannelProgramsSetting,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/channels/:id/programs",
    alias: "setChannelPrograms",
    description: `Spec cli-credentials FR-009 (S1). The only writer of &#x60;programs_allowed&#x60;; set_config and the generic config writer refuse it. Signed-in person&#x27;s browser session only; a stale revision answers 409.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: ChannelProgramsSetting,
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: ChannelProgramsSetting,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Conflict — e.g. resource already exists.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/channels/:id/routing",
    alias: "getChannelRouting",
    description: `Returns the routing configuration for the specified channel: its workspace binding and main agent, or — for an instance that is not yet bound — &#x60;bound: false&#x60; with empty ids (FR-128). Never an invented or legacy destination.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: ChannelRouting,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Channel ID not found.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/channels/:id/routing",
    alias: "setChannelRouting",
    description: `Binds the channel instance to a workspace and names its main agent. Both workspace_id and default_agent_id are required and nonblank (omnipus-system-agent FR-127, K14); there is no unbound mode and no global default agent. A missing or blank value is refused with 400 &quot;bind this channel to an agent in a workspace&quot; and changes nothing. Saving a valid binding clears the channel&#x27;s routing degradation (FR-129).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: ChannelRoutingUpdateRequest,
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: ChannelRouting,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Channel ID not found.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/channels/:id/test",
    alias: "testChannel",
    description: `Verifies required credential fields are configured without starting the channel. Returns success&#x3D;false with missing field list if required credentials are absent.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: ChannelTestResponse,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Channel ID not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/client-events/connection-outage",
    alias: "reportConnectionOutage",
    description: `A tab reports one lost connection after it reconnects (notifications spec §7.3, §14.4). The server writes one WARN &quot;client connection outage&quot; per report_id and stores nothing. A repeated report_id returns 204 and writes nothing new while it is among the last 1,000 ids of this process (kept 24 h). The body is at most 4 KiB. At most 10 reports per minute per user.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: ConnectionOutageReport,
      },
    ],
    response: z.void(),
    errors: [
      {
        status: 400,
        description: `&#x60;invalid_outage_report&#x60; — the body is over 4 KiB, does not match ConnectionOutageReport, or its times are out of order: &#x60;ended_at&#x60; before &#x60;started_at&#x60;, &#x60;last_confirmed_at&#x60; after &#x60;started_at&#x60;, a duration over 7 days, or &#x60;ended_at&#x60; more than 5 minutes after the server&#x27;s clock (notifications spec §5.3). Nothing is logged about an outage.
`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/commands",
    alias: "listCommands",
    description: `Returns the canonical slash commands available on the given surface (default web). Aliases and deprecated names are excluded. The web chat palette renders the web set as its single source of truth.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "surface",
        type: "Query",
        schema: z.enum(["web", "cli", "channel"]).optional(),
      },
    ],
    response: z.array(SlashCommand),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/config",
    alias: "getConfig",
    description: `Returns the full configuration (config.Config serialized; secrets redacted as &quot;[redacted]&quot; placeholders). Read by Settings → Gateway and the SPA&#x27;s config round-trip.
`,
    requestFormat: "json",
    response: z.object({ gateway: ConfigViewGateway }).partial().passthrough(),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/config",
    alias: "updateConfig",
    description: `Deep-merges the body into config.json (maps merge one level deep; scalars and arrays replace). Refusals, in order, before anything is written: 503 for a write that touches tools.mcp while dev_mode_bypass is active or the request has no configuration snapshot; 403 for a credential-like field (providers, or a key whose folded name contains api_key, secret or password — a raw GET /config echo is refused here); 403 for a blocked path (sandbox, security, credentials, gateway.users, agents.list, gateway.dev_mode_bypass, …); 400 for a merged result that changes any effective retention value — &quot;retention settings can only be changed through PUT /api/v1/settings/retention&quot; (Settings redesign #1519, FR-044) — or any effective Performance value — &quot;performance settings can only be changed through PUT /api/v1/performance&quot; (FR-100) — or that does not decode into the configuration (&quot;this write does not decode: …&quot;), or that would change the protected agent defaults (#904), or that leaves out a configured MCP server (&quot;nothing was saved, because these tool servers are missing from the new settings: …&quot;; a body without tools, or with a tools object without mcp, keeps all servers. With configured servers, null for either one and an mcp object with no or empty servers are refused. DELETE /mcp-servers/{id} removes one), or that changes the saved gateway.log_level while OMNIPUS_LOG_LEVEL is set (&quot;the log level is set by the OMNIPUS_LOG_LEVEL environment variable …&quot;, Settings redesign #1519, S-01). A changed agents.defaults.image_creation_model that fails the check of PUT /providers/image-model is a 400 with the same text and &#x60;field&#x60;. Sending agents.defaults replaces that whole block, so a missing image_creation_model counts as cleared. The read-only gateway.log_level_env_override is dropped from the body before the merge; it is never stored. A write that stored config.json and then failed to refresh the live settings answers 500 ErrorResponse with code &quot;saved_not_refreshed&quot; and details.keys naming the dotted keys the body changed — saved, not in use — with the keys recorded as apply_failed entries in GET /config/pending-restart inside the write lock, before the response is sent (FR-102). A failure before the write answers 500 without that code. A successful write answers 200 with the configuration map (the GET shape).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: z.object({}).partial().passthrough(),
      },
    ],
    response: z.object({ gateway: ConfigViewGateway }).partial().passthrough(),
    errors: [
      {
        status: 400,
        description: `Retention or Performance guard, protected agent defaults, a configured MCP server left out, a log level change while OMNIPUS_LOG_LEVEL is set, a merged result that does not decode, or a refused image model. Nothing was written.
`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Credential-like field or blocked path. Nothing was written.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Failed before the write (no code), or written and then the live refresh failed (code &quot;saved_not_refreshed&quot;, details.keys).
`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `dev_mode_bypass is active (RequireNotBypass guard).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/config/gateway/rotate-token",
    alias: "rotateGatewayToken",
    description: `Generates a new cryptographically random 64-hex-character gateway bearer token, persists it to config.json, triggers a hot reload, and returns the new token. The previous token is immediately invalidated. Use after security incidents or on a regular rotation schedule.
`,
    requestFormat: "json",
    response: RotateTokenResponse,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/config/pending-restart",
    alias: "getPendingRestart",
    description: `Returns an array of entries: (a) config keys whose persisted (disk) value differs from the boot-time applied value, with reason &quot;restart_required&quot;, and (b) hot-reloaded keys whose last save did not apply since boot, with reason &quot;apply_failed&quot;. The restart_required key list (RestartGatedKeys): sandbox.mode, sandbox.audit_log, sandbox.allowed_paths, sandbox.workspace_path_guard, session.dm_scope, gateway.host, gateway.port, gateway.public_url, tools.run_in_workspace.warmup_timeout_seconds, sandbox.filesystem_model, tools.exec.enable_proxy, security.platform_auth.issuer, security.platform_auth.client_id, security.platform_auth.instance_id, security.platform_auth.keys. Hot-reload keys (prompt-injection defense level, rate limits, sandbox.auto_approve) and God Mode never appear as restart_required. An empty array means no restart is needed. For an apply_failed entry, persisted_value is read from config.json at request time; a later successful apply of that key, or a restart, removes the entry.
`,
    requestFormat: "json",
    response: z.array(PendingRestartEntry),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `dev_mode_bypass is active (RequireNotBypass guard).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/credentials",
    alias: "listCredentials",
    description: `Lists all credential key names without values. Returns an empty array when no credentials are stored.
`,
    requestFormat: "json",
    response: z.array(z.string()),
    errors: [
      {
        status: 401,
        description: `Missing or invalid bearer token.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/credentials",
    alias: "setCredential",
    description: `Stores an encrypted credential. The key must be non-empty. Returns 201 Created on success.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: CredentialSetRequest,
      },
    ],
    response: z.object({ key: z.string() }).passthrough(),
    errors: [
      {
        status: 400,
        description: `Invalid JSON body.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `The key is owned by a connected program: &quot;&lt;reference&gt; belongs to the program &lt;name&gt;. Change it in Settings -&gt; Programs.&quot; No store change (spec cli-credentials FR-048).
`,
        schema: ErrorResponse,
      },
      {
        status: 422,
        description: `Key field is required (empty key).`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Credential store locked.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "delete",
    path: "/credentials/:key",
    alias: "deleteCredential",
    description: `Removes a credential by key. Returns 404 if not found. No X-Reauth-Token and no password (Settings redesign #1519, B7 / FR-056; ADR-022 corrected at landing): the existing sign-in, admin and bypass guards and the audit entry stay. Setting (POST /credentials) and rotating (POST /credentials/rotate) still require the reauth token.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "key",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: z
      .object({ status: z.literal("removed"), key: z.string() })
      .passthrough(),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Credential key not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `The key is owned by a connected program: &quot;&lt;reference&gt; belongs to the program &lt;name&gt;. Change it in Settings -&gt; Programs.&quot; No store change (spec cli-credentials FR-048).
`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Credential store locked.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/credentials/rotate",
    alias: "rotateCredentials",
    description: `Re-encrypts the entire credential vault under a new Argon2id key derived from new_passphrase (and a fresh salt). Sensitive change — the SPA confirms it with the operator before sending (ADR-0008 ruling 6). No restart is required; the in-memory key is updated in place.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: z.object({ new_passphrase: z.string().min(1) }),
      },
    ],
    response: z.object({ status: z.literal("rotated") }).passthrough(),
    errors: [
      {
        status: 400,
        description: `Invalid request (e.g. empty passphrase).`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Credential store locked.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/devices",
    alias: "listDevices",
    description: `Returns pending pairing requests and already-paired devices.
`,
    requestFormat: "json",
    response: DevicesResponse,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/doctor",
    alias: "getDoctorResults",
    description: `Returns the most recent health check results. Returns null when no health check has been run yet.
`,
    requestFormat: "json",
    response: DoctorResult,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/doctor",
    alias: "runDoctor",
    description: `Runs a fresh health check and returns the results.`,
    requestFormat: "json",
    response: DoctorResult,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/gateway/god-mode",
    alias: "getGodMode",
    description: `Returns whether god mode (&quot;bypass-permissions&quot;) is currently active (&#x60;enabled&#x60;), whether it is available in this build/boot (&#x60;available&#x60;), and whether this build supports it at all (&#x60;supported&#x60;).
`,
    requestFormat: "json",
    response: GodModeStatus,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Unavailable (dev_mode_bypass active).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/gateway/god-mode",
    alias: "setGodMode",
    description: `Flips the global god-mode (&quot;bypass-permissions&quot;) switch. When the build supports god mode AND this boot was already authorized (see GodModeStatus.available), the toggle applies or reverts the override live (no restart) — every agent&#x27;s tool policy is floored at &quot;allow&quot;, the kernel sandbox&#x27;s filesystem confinement and network port controls are off, and outbound network access is open for the shell tool, regardless of per-agent profiles. An agent&#x27;s own stricter tool policy, an operator deny command rule, and the shell&#x27;s own outside-workspace write refusal are never overridden by this switch — that refusal still applies, it just never prompts. When enabling from a boot that was NOT yet authorized, this call persists authorization (sandbox.god_mode_allowed) and the runtime switch (sandbox.god_mode) to config and returns restart_required&#x3D;true — the override only takes effect after the gateway restarts. Disabling is always applied live. Audit logging, the prompt-injection guard, and rate limiting stay on. High blast radius — secured by RequireNotBypass (dev_mode_bypass returns 503); the SPA additionally confirms the flip with the operator before sending (ADR-0008 ruling 6). Returns 403 when enabling and god mode is not SUPPORTED in this build (compiled with nogodmode). Every toggle is audit-logged with the acting user.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: z.object({ enabled: z.boolean() }),
      },
    ],
    response: GodModeUpdateResponse,
    errors: [
      {
        status: 400,
        description: `Invalid request body.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Unavailable (dev_mode_bypass active).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/gateway/restart",
    alias: "restartGateway",
    description: `Triggers a graceful self-restart: the gateway replies immediately, then drains in-flight work and re-execs the process (or exits cleanly for a supervisor). Used to apply restart-gated settings from the UI without a manual process bounce. The response gives the SPA a status + drain estimate so it can poll /health (and reconnect the WS) to detect the gateway going down and coming back up. High blast radius, secured by RequireNotBypass; dev_mode_bypass returns 503.
`,
    requestFormat: "json",
    response: GatewayRestartResponse,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Restart unavailable (dev_mode_bypass active).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/health",
    alias: "getHealth",
    description: `Returns HTTP 200 with status &quot;ok&quot; when the gateway is serving, and HTTP 503 with status &quot;degraded&quot; plus a reason on a gateway-fatal condition (agent loop dead, config reload failed). The audit_* and catalog fields describe a degraded SUBSYSTEM while the gateway itself is still serving and never change the status code — a stale provider catalog (ADR-067 FR-037) makes the model picker less accurate, it does not take the process out of rotation. No authentication required.
`,
    requestFormat: "json",
    response: HealthResponse,
    errors: [
      {
        status: 404,
        description: `Not used — gateway is always healthy or not reachable.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Gateway is degraded; the body names the reason.`,
        schema: HealthResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/integrations/providers",
    alias: "getIntegrationProviders",
    description: `Returns every configurable non-LLM integration provider — web-search engines (SearchProvider) and voice-input transcribers (Transcriber) — plus which provider is active for each kind (FR-12.1). API keys are never returned; configured reflects whether a key is present. ADR-096: the response also carries the resolved web-search roles (default_search, fallback_search) and each search row reports usable and its fallback flags, built from post-reload state. Requires authentication.
`,
    requestFormat: "json",
    response: IntegrationProvidersResponse,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/integrations/providers/:id",
    alias: "updateIntegrationProvider",
    description: `Stores an API key, removes a saved search key with clear_api_key:true, and/or assigns the provider its role (FR-12.1). Removal switches only that service off and preserves the raw default, fallback and migration marker. It rejects any api_key, active or fallback field, voice/keyless services, undecided roles and shared/custom credential references before writes; ownership conflicts return 409. Success requires deletion, runtime disabling, confirmed reload and audit recording. Partial failures return a non-success error describing what persisted. Removal does not revoke the upstream key. ADR-096: storing a key is separable from assigning a role — an api_key alone changes no role; on search providers active assigns the default (and switches the provider on), fallback true assigns the fallback, fallback false sets the fallback to none (&quot;No fallback&quot;), an explicit false on active is rejected 400, and active plus fallback naming the same provider is rejected 400. The write is made live in the same request — a config reload runs before the response, so the response is built from post-reload state (ADR-096 FR-033) — and a default whose key still does not resolve after that reload is rejected 400 (&quot;needs an API key&quot;). Keys are stored encrypted (AES-256-GCM) in credentials.json; only the credential reference is written to config.json. This is a sensitive settings change: in local mode the caller must first obtain a re-auth token (POST /auth/reauth) and replay it in the X-Reauth-Token header — requests without a valid, unexpired token are rejected 403; in platform mode there is no local password to re-type, so the authenticated session is the guard and the SPA confirms the change with the operator before sending (ADR-0008 ruling 6). Requires authentication.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: IntegrationProviderUpdateRequest,
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: IntegrationProvidersResponse,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Conflict — e.g. resource already exists.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Service unavailable — e.g. credential store locked.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/integrations/providers/:id/check",
    alias: "checkSearchProviderConnection",
    description: `Runs one real, potentially chargeable search for &quot;Omnipus&quot; through the addressed keyed search client with its saved key, one result where supported, and the cheapest supported depth within the saved cap. Requires authenticated administrator access, but no password step-up: this neither reveals nor changes a secret. A saved key and runtime-usable service are required. No fallback, key rotation, retry, discovery, result fetch or cached success. A 15-second total context deadline cancels on disconnect and does not lengthen a shorter client deadline. Per instance and service, one check may be in flight and at most one check is admitted every 30 seconds, including failures. Local limiting returns 429 with Retry-After and performs no outbound call. Completed upstream outcomes, including valid empty results and upstream failures, return 200 with normalized categories and no upstream payload or key. Gateway/internal failures remain non-2xx. If the service&#x27;s key or configuration generation changes after admission and before completion, the server discards the upstream outcome and returns 409 with the fixed error &quot;The key changed while checking. Check again.&quot; No key identity, fingerprint or generation is returned. Configuration and roles are unchanged; clients refresh readiness separately.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: z.object({}).partial().strict(),
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: SearchProviderCheckResponse,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `The saved connection is not ready, or its key/configuration changed while checking. A changed generation discards the provider outcome and returns &quot;The key changed while checking. Check again.&quot;
`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Service unavailable — e.g. credential store locked.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/library/:workspace_id/content",
    alias: "getLibraryContent",
    description: `Returns the text content of the file at path for the SPA editor (library-spec.md D-5), with explicit is_text / too_large fields so the SPA falls back to GET .../download rather than guessing from the content field. Returns 403 if path resolves outside the workspace&#x27;s work tree; 404 if path does not exist or names a directory. The 200 response&#x27;s ETag header carries the file&#x27;s current version token (ADR-083 EMB-007/EMB-007a) even when the body omits content (binary or too_large) — read the file&#x27;s own bytes to compute it rather than hashing the response body, which would collide for every binary/too_large file. Send the bare (unquoted) value back as expect_version on a subsequent PUT .../content or PUT .../content-binary.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "workspace_id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "path",
        type: "Query",
        schema: z.string(),
      },
    ],
    response: LibraryContentResponse,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/library/:workspace_id/content",
    alias: "putLibraryContent",
    description: `Writes text content to the file at the given workspace-relative path (library-spec.md D-5), creating the file if it does not already exist and overwriting any existing content entirely. Returns 403 if path resolves outside the workspace&#x27;s work tree; 404 if the path&#x27;s parent directory does not exist. Requires expect_version (ADR-083 EMB-001/EMB-007, founder ruling N2): 400 if absent, empty, or sent in the quoted wire form; 409 with a LibraryConflictError body if the file&#x27;s current token no longer matches. The comparison and the write occur inside one acquisition of the same lock the agent write path takes.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: LibraryContentRequest,
      },
      {
        name: "workspace_id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: LibraryEntry,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `expect_version no longer matches the file&#x27;s current version — it changed since the caller last read it.
`,
        schema: LibraryConflictError,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/library/:workspace_id/content-binary",
    alias: "putLibraryContentBinary",
    description: `Sibling of PUT .../content for content that is not valid UTF-8 text (a filled PDF, an image, any other binary attachment) — see LibraryBinaryContentRequest&#x27;s description for why the text route cannot carry it. Writes the base64-decoded bytes to the file at the given workspace-relative path, creating the file if it does not already exist and overwriting any existing content entirely. Returns 400 if content_base64 is not valid base64 or decodes to more than 25 MB, or if expect_version is absent, empty, or sent in the quoted wire form (ADR-083 EMB-001/EMB-007, founder ruling N2). Returns 403 if path resolves outside the workspace&#x27;s work tree; 404 if the path&#x27;s parent directory does not exist; 409 with a LibraryConflictError body if the file&#x27;s current token no longer matches expect_version. The comparison and the write occur inside one acquisition of the same lock the agent write path takes.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: LibraryBinaryContentRequest,
      },
      {
        name: "workspace_id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: LibraryEntry,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `expect_version no longer matches the file&#x27;s current version — it changed since the caller last read it.
`,
        schema: LibraryConflictError,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/library/:workspace_id/download",
    alias: "downloadLibraryFile",
    description: `Streams the raw bytes of the file at path with a best-effort Content-Type and a Content-Disposition attachment filename. The binary counterpart to GET .../content — used for non-text files and for text files GET .../content reports as too_large. Returns 403 if path resolves outside the workspace&#x27;s work tree; 404 if path does not exist or names a directory. The 200 response&#x27;s ETag header carries the same version token GET .../content would return for this path (ADR-083 EMB-007/EMB-007a — byte-identical between the two doors), read directly off the streamed bytes so the annotated-PDF editor — whose only read on its save path is this endpoint — can capture it and send it back as expect_version on PUT .../content-binary. Set on this operation ONLY, never inside the shared byte-stream helper other Library routes reuse, so Range requests and conditional GETs on those other routes are unaffected (ADR-083 EMB-007b).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "workspace_id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "path",
        type: "Query",
        schema: z.string(),
      },
    ],
    response: z.void(),
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/library/:workspace_id/entries",
    alias: "listLibraryEntries",
    description: `Lists the entries directly inside the given workspace-relative directory path (library-spec.md D-2 — entries are paths, not UUIDs). Omit path or pass an empty string to list the work-tree root — the Library explorer shows the WHOLE work/ directory, not merely the reserved work/.library/ upload directory (that is just one entry inside it). By default, entries whose name begins with a dot (&quot;.&quot;) are omitted from the listing — see include_hidden to include them and LibraryEntry.is_hidden for the definition. Returns 403 if path resolves outside the workspace&#x27;s work tree (traversal or an out-of-root symlink); 404 if the workspace or the directory itself does not exist.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "workspace_id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "path",
        type: "Query",
        schema: z.string().optional().default(""),
      },
      {
        name: "include_hidden",
        type: "Query",
        schema: z.boolean().optional().default(false),
      },
      {
        name: "include_views",
        type: "Query",
        schema: z.boolean().optional().default(false),
      },
    ],
    response: z.array(LibraryEntry),
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "delete",
    path: "/library/:workspace_id/entries",
    alias: "deleteLibraryEntry",
    description: `Deletes the file or directory at the given workspace-relative path. Deleting a directory removes it and everything under it. Returns 403 if path resolves outside the workspace&#x27;s work tree; 404 if nothing exists at path.

Chat copies (#1449 D26, FR-086): deleting a file that has an associated chat copy (LibraryEntry.chat_copy; the media entry whose library_path names this file, in the same workspace) also deletes that chat copy, bytes and media entry. Deleting a directory does so for every associated file inside it. Retention owners (session reference counts, group retention) never block an explicit deletion, and nothing recreates a deleted copy. Order: chat copy first, Library file last, so a failure leaves the entry listed and a repeat completes the work; a chat copy that is already gone counts as removed. 204 when both are removed; 500 ErrorResponse &quot;could not delete &lt;name&gt; completely&quot; when either removal failed (the Library file is then still present). Every chat that showed the file then shows it as unavailable. Deleting a group never deletes files (D19).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "workspace_id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "path",
        type: "Query",
        schema: z.string(),
      },
    ],
    response: z.void(),
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/library/:workspace_id/files/search",
    alias: "searchFiles",
    description: `ADR-081 / unified-search-and-grep-spec.md workstream B: the index-free, bounded file search over the workspace&#x27;s confined Library root (work tree and mounts). Names/paths always match; text-file content matches under the byte/match/depth/deadline bounds; binaries (NUL heuristic) and per-file-cap remainders are skipped and counted.

HONESTY: any bound stopping the walk sets truncated with a machine-readable reason; limit clamps are echoed in limits_applied; a walk/mount root lost mid-search is root_lost, never a quiet empty result. The SPA bar sends regex:false always (a person&#x27;s query is a literal with smart-case); regex:true is the explicit API/tool opt-in.

Concurrency: at most 2 walks run per gateway (shared with the agent grep tool); excess requests receive 429 with Retry-After. A client disconnect cancels the server-side walk. POST rather than GET because a free-text query does not belong in a URL that lands in request logs.

Filters (#2205): file_types (seven named sets), modified_after / modified_before, created_after / created_before (on or after the start, strictly before the end) and min_size_bytes / max_size_bytes (both inclusive). Filters combine with AND, with each other and with the words and globs. While any filter is set, or the query is empty, only files are hits — folders are still searched through but never listed; an empty query with at least one filter lists every matching file, sorted by path, possibly cut off with a stated reason. Creation times are read only when a created bound is set; a file of unknown creation time never matches one and is counted in stats.files_without_created_date. Decoding is strict: an unknown body member is refused with 400 and runs no search. Every invalid input is refused with 400 and runs no search, whatever the gateway&#x27;s inbound schema validation setting; with that setting off (the default) the error text is exactly one of &quot;modified_after must be earlier than modified_before&quot;, &quot;created_after must be earlier than created_before&quot;, &quot;min_size_bytes must not be negative&quot;, &quot;max_size_bytes must not be negative&quot;, &quot;min_size_bytes must not be greater than max_size_bytes&quot;, &quot;unknown file type: &lt;name&gt;&quot;, &quot;file_types must not repeat a type: &lt;name&gt;&quot;, &quot;file_types must have at most 7 entries&quot;, &quot;query is required; send an empty string to list files by filters alone&quot;, &quot;query is required unless a filter is set&quot;, or &quot;invalid JSON body&quot; (unknown member, malformed date, wrong value type, integer beyond 64 bits); with it on, the schema check may refuse first with its own 400 text. Checks run in this order: decoding, query present and a string, the existing words/path/glob bounds, file_types (count, then unknown, then repeat), sizes (negative, then min greater than max), modified range, created range, the empty-words rule. An explicit null in a filter field means the same as omitting it; query stays required and non-null.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: FileSearchRequest,
      },
      {
        name: "workspace_id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: FileSearchResponse,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/library/:workspace_id/inline-disposition",
    alias: "getLibraryInlineDisposition",
    description: `Returns the server&#x27;s own answer for one file: allow-listed for inline display or not, the extension-derived Content-Type it will be served with, which SPA renderer should draw it, and whether drawing it makes the browser execute it (ADR-067 D15).

Exists so the SPA never re-derives any of that from the filename. The allow-list and the extension-to-type table are compiled into the binary and are the single source of truth (FR-015a, FR-015b); a second copy in TypeScript would be a second answer, and the two would disagree the first time an extension was added to one of them.

Returns 403 if path resolves outside the workspace&#x27;s work tree; 404 if path does not exist or names a directory.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "workspace_id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "path",
        type: "Query",
        schema: z.string(),
      },
    ],
    response: LibraryInlineDisposition,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/library/:workspace_id/knowledge",
    alias: "getKnowledgeBaseInfo",
    description: `Marker-based detection (ADR-067 FR-020, FR-021): a folder is a knowledge base when its root contains .omnipus-vault/ or .obsidian/. File CONTENT is never read to decide this.

Returns 200 with is_knowledge_base&#x3D;false for an ordinary folder — that is an answer, not an error. A marker that exists but cannot be read is reported through detection_error rather than silently downgrading the folder to ordinary (E-9).

Carries no index counts. Index progress is a streaming state pushed over the WebSocket as knowledge_index_progress (FR-080); polling this endpoint for it is the mistake that contract is written to prevent.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "workspace_id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "path",
        type: "Query",
        schema: z.string(),
      },
    ],
    response: KnowledgeBaseInfo,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/library/:workspace_id/knowledge/base-views",
    alias: "getKnowledgeBaseViews",
    description: `Lists the saved views whose &#x60;source&#x60; names the given &#x60;.base&#x60; file, with the slug each one is actually addressed by, its display label, its kind, and whether it can be served at all — plus the enclosing collection, so a caller can evaluate any of them without a second lookup.

THE SLUG IS THE SERVER&#x27;S TO GIVE. Import is one-shot (FR-102) and the importer&#x27;s SlugRegistry appends a collision counter that nothing outside it can reconstruct, so a client that re-derived slugs by parsing the &#x60;.base&#x60; file mapped two colliding view names onto one slug and rendered the first view&#x27;s rows under the second view&#x27;s name. Every &#x60;name&#x60; here is read from the saved view file itself and must be passed VERBATIM to GET .../knowledge/view.

A &#x60;.base&#x60; outside any knowledge base answers 200 with is_knowledge_base&#x3D;false and no views: nothing imported it, so it has no views to run, which is a stated answer rather than an error. View files that name this base but failed to load are counted in unloadable_count rather than silently reducing the list.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "workspace_id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "path",
        type: "Query",
        schema: z.string(),
      },
    ],
    response: KnowledgeBaseViews,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/library/:workspace_id/knowledge/find",
    alias: "findVault",
    description: `The human-facing counterpart to the agent&#x27;s knowledge_find tool (library-b-c-design-2026-09-07 §C1). One free-text query is answered across three kinds at once: notes matched by body text (with a snippet), records matched by their typed property values, and saved views matched by name or label.

It runs over the SAME engine the agent uses (pkg/vaultprops.OpenFindEnv + pkg/records/knowledgefind.Find), so it inherits that engine&#x27;s prefix-matching, coverage and freshness behaviour — there is no second search engine.

Honest states: an empty result is EMPTY, not an error. When the index is not ready (never built, or still catching up with disk), the response is complete&#x3D;false with a complete_reason carrying the freshness signal, so the UI can say &quot;still indexing&quot; rather than &quot;no results&quot;. A collection outside the caller&#x27;s workspace scope returns the same empty-but-complete shape rather than a permission error, so the error channel cannot be used to probe for collections the caller may not see. POST rather than GET because a free-text query does not belong in a URL that lands in request logs.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: VaultSearchRequest,
      },
      {
        name: "workspace_id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: VaultSearchResponse,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/library/:workspace_id/knowledge/graph",
    alias: "getKnowledgeGraph",
    description: `One operation serves all five graph queries (FR-051) because they differ only in which subgraph is selected, not in what a link is.

Link resolution follows a fixed ladder — exact path, unique basename, shortest path, lexicographic (FR-040) — and an ambiguous basename is resolved by that rule AND reported as ambiguous (FR-041): resolving it is not a licence to stay quiet about it. A link with no match, or one whose target lies outside the collection root, is reported unresolved and the target is not read (FR-042, FR-043). Symbolic links are skipped and reported rather than followed (FR-044), which is also how a symlink loop terminates.

Every query is bounded by hop count and node count (FR-054) and reports its own truncation, so a small graph is never mistaken for a clipped one.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "workspace_id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "collection_id",
        type: "Query",
        schema: z.string(),
      },
      {
        name: "kind",
        type: "Query",
        schema: z.enum([
          "links",
          "backlinks",
          "unresolved",
          "orphans",
          "neighbourhood",
        ]),
      },
      {
        name: "path",
        type: "Query",
        schema: z.string().optional(),
      },
      {
        name: "paths",
        type: "Query",
        schema: z.array(z.string().min(1)).min(1).optional(),
      },
      {
        name: "hops",
        type: "Query",
        schema: z.number().int().gte(1).optional(),
      },
      {
        name: "limit",
        type: "Query",
        schema: z.number().int().gte(1).optional(),
      },
    ],
    response: KnowledgeGraphResponse,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/library/:workspace_id/knowledge/outline",
    alias: "getKnowledgeOutline",
    description: `Returns the heading outline that drives the reading rail, for ANY markdown file — whether or not it belongs to a knowledge base (FR-062). An outline is parsed from the one file in hand and needs no index, which is exactly why search and backlinks stay knowledge-base-only: those do need one. The is_knowledge_base field tells the client which other rail panels it may offer.

Headings come back as a FLAT list in document order with nesting carried by level, not as a tree — a document that skips from H1 to H3 has one honest representation that way, where a tree would force the server to invent an intermediate heading the author never wrote.

Frontmatter that is not valid YAML is reported through frontmatter_malformed; the file is still outlined and still indexed for body text (E-17).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "workspace_id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "path",
        type: "Query",
        schema: z.string(),
      },
    ],
    response: KnowledgeOutline,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/library/:workspace_id/knowledge/record-schema",
    alias: "getRecordSchema",
    description: `CW-4 (ADR-083 EMB-094). Wires RecordSchema — previously reachable only from the agent-facing record_schema tool — to the gateway/SPA boundary, so the browser can read a record type&#x27;s field declarations for itself: which properties exist, their declared type and arity, and (for &quot;enum&quot;) the closed value set. Without this, an inline record editor (US-10) has no way to decide whether a cell may be offered an editor at all.

ADR-068 D0: Omnipus ships no record types of its own. An empty &#x60;types&#x60; array on a vault that has declared none is the correct answer, not a broken installation. Scoped to the calling caller&#x27;s workspace (FR-060) — a schema declared in a vault mounted only into another workspace is not in this list, indistinguishable from it not existing (FR-062).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "workspace_id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: RecordSchema,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/library/:workspace_id/knowledge/records",
    alias: "writeVaultRecord",
    description: `CW-7 (ADR-083 EMB-085, EMB-086, EMB-087). Wires RecordWriteRequest — previously reachable only from an agent-facing record-write tool — to the gateway/SPA boundary, as the ONE write door an inline record editor (US-10) uses: the same lock, version compare-and-swap, atomic write and audit path an agent&#x27;s write already goes through (EMB-085). This is deliberately NOT the whole-file Library save endpoint and NOT the raw frontmatter property-setter, neither of which carries this contract&#x27;s guards.

&#x60;mode&#x60; SAYS WHICH OPERATION THIS IS — it is never inferred from which optional fields happen to be set. &#x60;mode: create&#x60; requires &#x60;path&#x60; and mints the identifier server-side (FR-036); &#x60;mode: update&#x60; requires &#x60;id&#x60; and &#x60;version_token&#x60;. A field belonging to the other variant is a 400 naming it, so an update that lost its &#x60;id&#x60; can no longer land as a duplicate note with its version token discarded.

On update a stale token is refused with 409 and the typed KnowledgeConflictError body naming the path and both versions (EMB-086), the field is left untouched on disk (FR-042), and the refusal is audited. A refused write is never retried automatically by the server (EMB-087) — the caller decides.

RELATIONS AND PERSON PROPERTIES ARE NOT WRITABLE HERE (ADR-068 FR-045) — see RelationWriteRequest — and a property this record type&#x27;s schema describes as derived is rejected, not honoured (D9, FR-046). A record&#x27;s title and path are never editable through an update (EMB-089) — &#x60;path&#x60; is not an accepted field on that variant at all, so a caller that believed it was moving the note is told so rather than having the field ignored.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: RecordWriteRequest,
      },
      {
        name: "workspace_id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: VaultRecord,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `version_token no longer matches the record&#x27;s current version — it changed on disk since the caller last read it (EMB-086).
`,
        schema: KnowledgeConflictError,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/library/:workspace_id/knowledge/records/:id",
    alias: "getVaultRecord",
    description: `CW-4 (ADR-083 EMB-094). Wires VaultRecord — previously reachable only from agent-facing record tools — to the gateway/SPA boundary. Returns the record&#x27;s declared properties and their current values, together with its &#x60;version_token&#x60; (the same opaque content-hash token as KnowledgeConflictError and VaultFindRow.version_token, computed by pkg/knowledge/version.go), so a caller that only has a record id — for example one named by a relation cell a view answer marked non-editable — can open it directly, and so a client can refresh a record&#x27;s full field set after a write that changed more than the one field it sent (EMB-092).

A record IS the note (ADR-068 D1); a note whose type matches no schema is simply not a record and is reported as not found here. Derived values — counts, sums, relation inverses — are NEVER present as stored properties (D9, FR-046): they are computed at query time, not carried on this read.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "workspace_id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: VaultRecord,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/library/:workspace_id/knowledge/records/:id/relation",
    alias: "writeVaultRecordRelation",
    description: `GAP-02 / #700 (2026-09-14 fix round). Wires RelationWriteRequest — previously a contract component with no path, its verbs served only by the agent&#x27;s knowledge_edit tool — to the gateway/SPA boundary, so the web&#x27;s relation and person pickers have a door. It goes through the SAME write machinery an agent&#x27;s write uses: the same exported NoteEdit splice primitives (AddListValue / RemoveListValue / SetPropertyList / SetPropertyScalarChecked / RemoveProperty), the same locked compare-and-swap EditNote, and the same post-write index refresh — no parallel splice logic on the gateway side.

FR-045&#x27;s semantics are preserved verbatim: add and remove touch one target each and leave every other edge alone; replace is a named, destructive verb (an empty targets list clears the property, and is the ONLY op that accepts one); a no-op add or remove is reported as &#x60;changed: false&#x60;, never an error, and rotates no version token.

FR-035 is enforced for scalar (many: false) relations: adding a second target to a filled slot is refused with 400 naming op &quot;replace&quot; as the way to move a single-slot relation. A property that is not a relation/person, or that is derived, is refused with 400 naming the expected shape — the same refusals the agent door renders.

A stale version_token is refused with 409 and the typed KnowledgeConflictError body, exactly like a record update.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: RelationWriteRequest,
      },
      {
        name: "workspace_id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: RelationWriteResponse,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `version_token no longer matches the record&#x27;s current version — it changed on disk since the caller last read it.
`,
        schema: KnowledgeConflictError,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/library/:workspace_id/knowledge/view",
    alias: "getKnowledgeViewResult",
    description: `Resolves a saved view by name within one in-scope knowledge base, evaluates its filter/grouping/aggregation through the SAME engine knowledge_find uses (there is exactly one query engine), and returns the view&#x27;s resolved part stack with every aggregate precomputed server-side (view-kinds-design-2026-09-03 §7) — per-group subtotals and totals ONCE PER UNIT VALUE, never across units (G2), with rows whose unit is missing shown, excluded from every total and counted (G3). A legacy view with no &#x60;parts&#x60; serves as its single layout-derived part.

A view that cannot be answered — unknown, stored disabled (FR-105), refused at load, a layout with no drawable part, or an engine refusal — returns 200 with &#x60;refusal&#x60; set and empty parts/rows, so the client can show WHY. A collection_id outside this workspace&#x27;s scope answers exactly like an unknown view (FR-052/FR-053): the error channel must not confirm what exists elsewhere.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "workspace_id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "collection_id",
        type: "Query",
        schema: z.string(),
      },
      {
        name: "view",
        type: "Query",
        schema: z.string(),
      },
    ],
    response: ViewResult,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/library/:workspace_id/knowledge/views",
    alias: "listKnowledgeViews",
    description: `Lists ALL of a collection&#x27;s saved views — the &#x60;.omnipus-vault/views/&#x60; directory this collection owns, NOT the views of one &#x60;.base&#x60; file (UAT D-13, web half). A view authored with knowledge_configure&#x27;s create_view/write_view writes a saved view file and no &#x60;.base&#x60; at all, so before this endpoint such a view answered correctly over the API while having no UI surface: the base-views listing is file-addressed and cannot see it.

Each entry carries the slug it is actually addressed by (pass it VERBATIM to GET .../knowledge/view), its display label, its kind, whether it can be served, and — for an imported view — the &#x60;.base&#x60; it came from. Base previews and dashboard embeds keep listing by source; this is the collection&#x27;s own list.

A collection_id outside this workspace&#x27;s scope returns the same empty-but-complete shape as an unknown collection (FR-052/FR-053) — never a 403 or 404, which would confirm the collection exists. View files the loader rejected are counted in unloadable_count and named in unloadable, never silently dropped.

The loader is the one the Library listing uses (include_views on GET .../entries): it reads only regular files inside the knowledge base (never a link), at most 256 KiB per file, 128 files per folder and 4 MiB per load. A view file it does not read is not listed, cannot be opened through GET .../knowledge/view, and is named in unloadable.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "workspace_id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "collection_id",
        type: "Query",
        schema: z.string(),
      },
    ],
    response: KnowledgeCollectionViews,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/library/:workspace_id/mkdir",
    alias: "createLibraryDirectory",
    description: `Creates the directory at path, creating any missing intermediate directories along the way (mkdir -p semantics) — the sole directory-creation primitive the Library API exposes. Idempotent: returns 200 if a directory already exists at path; 201 if a new directory (or chain of directories) was created. Returns 403 if path resolves outside the workspace&#x27;s work tree; 409 if a regular FILE already exists at path.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: z.object({ path: z.string().min(1) }),
      },
      {
        name: "workspace_id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: LibraryEntry,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Conflict — e.g. resource already exists.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/library/:workspace_id/rename",
    alias: "renameLibraryEntry",
    description: `Renames or moves the entry at &quot;from&quot; to &quot;to&quot; within this single workspace&#x27;s work tree (library-spec.md D-2). &quot;to&quot; may name a different parent directory than &quot;from&quot;, so this operation doubles as an in-workspace move. This is same-workspace sugar over POST /library/move (equivalent to calling it with from_workspace_id &#x3D;&#x3D; to_workspace_id &#x3D;&#x3D; {workspace_id}) — kept as a dedicated operation, alongside /library/move, so a caller doing only in-workspace renames never needs to know its own workspace id twice. Returns 400 if &quot;to&quot; begins with a &quot;..&quot; segment anywhere in the path (rejected outright as a sanity check — such a name isn&#x27;t a traversal, but this package&#x27;s hidden-entry heuristic also matches it, so it would otherwise succeed and immediately vanish from the default listing); 403 if either path resolves outside the workspace&#x27;s work tree; 404 if nothing exists at &quot;from&quot; OR &quot;to&quot;&#x27;s parent directory does not exist yet (this operation deliberately does NOT auto-create missing destination directories — the message names the specific missing directory; create it first with POST /library/{workspace_id}/mkdir); 409 if an entry already exists at &quot;to&quot;. A rename keeps a file&#x27;s chat-copy association (#1449 D26): the media entry&#x27;s library_path follows the file.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: LibraryRenameRequest,
      },
      {
        name: "workspace_id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: LibraryEntry,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Conflict — e.g. resource already exists.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/library/:workspace_id/upload",
    alias: "uploadLibraryFiles",
    description: `Streams a multipart upload directly into the given workspace-relative directory (library-spec.md D-1 — uploads land as real, named files inside the work tree, de-duplicated with a numeric suffix on collision). Omit path or pass an empty string to upload into the work-tree root. Returns 403 if path resolves outside the workspace&#x27;s work tree; 404 if the target directory does not exist.
`,
    requestFormat: "form-data",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: uploadLibraryFiles_Body,
      },
      {
        name: "workspace_id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "path",
        type: "Query",
        schema: z.string().optional().default(""),
      },
    ],
    response: LibraryUploadResponse,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/library/:workspace_id/vaults",
    alias: "createVault",
    description: `Creates a folder at parent_rel_path/name (or the work-tree root when parent_rel_path is omitted) and initialises it as an Omnipus knowledge base: the .omnipus-vault/ marker (FR-022/FR-023) plus empty records/ and views/ control-plane directories, so knowledge_configure can write record types and saved views into it immediately. Rejects (409) if an entry already exists at the resulting path — this endpoint never adopts or converts an existing folder. Returns 403 if the resulting path resolves outside the workspace&#x27;s work tree; 404 if parent_rel_path does not exist.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: CreateVaultRequest,
      },
      {
        name: "workspace_id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: LibraryEntry,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Conflict — e.g. resource already exists.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/library/copy",
    alias: "copyLibraryEntry",
    description: `Copies the entry at from_path (inside from_workspace_id&#x27;s work tree) to to_path (inside to_workspace_id&#x27;s work tree), leaving the source in place. Directory copies are recursive. Not scoped under {workspace_id} for the same reason as /library/move — see LibraryTransferRequest. Cross-workspace transfer is permitted for the authenticated UI/CLI user only — never for an agent tool; agents stay confined to their own workspace&#x27;s work tree (enforced server-side). Returns 403 if either path resolves outside its workspace&#x27;s work tree; 404 if from_workspace_id/to_workspace_id does not exist, nothing exists at from_path, OR to_path&#x27;s parent directory does not exist yet — this operation deliberately does NOT auto-create missing destination directories (matching &#x60;cp&#x60; semantics), but the 404 message names the specific missing directory rather than a bare &quot;not found&quot;; create it first with POST /library/{workspace_id}/mkdir. 409 if an entry already exists at to_path. A copy is a new file with no chat-copy association (#1449 D26): deleting the copy removes only the copy.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: LibraryTransferRequest,
      },
    ],
    response: LibraryEntry,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Conflict — e.g. resource already exists.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/library/move",
    alias: "moveLibraryEntry",
    description: `Moves the entry at from_path (inside from_workspace_id&#x27;s work tree) to to_path (inside to_workspace_id&#x27;s work tree). Not scoped under {workspace_id} like the other Library operations because source and destination can be different workspaces — see LibraryTransferRequest. A same-workspace move (from_workspace_id &#x3D;&#x3D; to_workspace_id) is exactly what POST /library/{workspace_id}/rename does as same-workspace sugar over this operation. Cross-workspace transfer is permitted for the authenticated UI/CLI user only — never for an agent tool; agents stay confined to their own workspace&#x27;s work tree (enforced server-side). Returns 403 if either path resolves outside its workspace&#x27;s work tree; 404 if from_workspace_id/to_workspace_id does not exist, nothing exists at from_path, OR to_path&#x27;s parent directory does not exist yet — this operation deliberately does NOT auto-create missing destination directories (matching &#x60;mv&#x60; semantics), but the 404 message names the specific missing directory rather than a bare &quot;not found&quot;; create it first with POST /library/{workspace_id}/mkdir. 409 if an entry already exists at to_path. Chat copies (#1449 D26): a move inside one workspace keeps a file&#x27;s chat-copy association (the media entry&#x27;s library_path follows the file). A move to another workspace drops it: the moved file becomes an ordinary file there and its chat copy stays in the original workspace.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: LibraryTransferRequest,
      },
    ],
    response: LibraryEntry,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Conflict — e.g. resource already exists.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/library/preview-token",
    alias: "mintLibraryPreviewToken",
    description: `Mints the path-bearing credential a SANDBOXED preview needs (ADR-067 FR-003a, FR-003f). A document served under the isolation policy has an opaque origin, so it can send neither the SameSite&#x3D;Strict session cookie nor an Authorization header on its own &lt;link&gt;, &lt;script&gt;, font or media requests — without this token an HTML bundle simply cannot load its own subresources.

Minting is authenticated and never widens access: the caller must already be able to read the path, and the grant covers one workspace and one path only — a single file, or one bundle root and its descendants (FR-003b). The token lives 15 minutes and is also invalidated by logout, mount revoke, and deletion or move of the named path (FR-003d).

Re-minting returns a NEW token and invalidates the previous one (FR-003m). There is no renewal endpoint.

Both this endpoint and the /library-preview/&lt;token&gt;/&lt;path&gt; serving prefix are rate-limited, and a session may hold at most 8 live tokens; a 9th mint request is refused with 429 (FR-003k).

The serving prefix itself is deliberately NOT in this document: it is a bare, token-authenticated path on the main listener (ADR-044 shape) that returns file bytes or an HTML error page, carries no JSON contract, and answers GET and HEAD only — every other method is 405 with Allow: GET, HEAD (FR-003j).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: LibraryPreviewTokenRequest,
      },
    ],
    response: LibraryPreviewTokenResponse,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "delete",
    path: "/library/preview-token/:token",
    alias: "revokeLibraryPreviewToken",
    description: `Invalidates one preview token immediately (UAT 2026-09-13 D-110). Closing a preview used to leave its token answering 200 for the rest of its 15-minute lifetime; the only revocation was opening ANOTHER preview in the same pane. The SPA calls this when a preview pane is closed so the URL stops working the moment the reader is done with it.

Idempotent and deliberately uninformative: 204 whether the token was live, already expired, already revoked, or never existed (FR-003n — a 404 here would be an oracle for whether a token ever existed). The caller must be authenticated, but any session may revoke any token it holds: knowing the value IS holding the credential, and revoking it can only narrow access.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "token",
        type: "Path",
        schema: z.string().min(1).max(128),
      },
    ],
    response: z.void(),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/library/workspaces",
    alias: "listLibraryWorkspaces",
    description: `Backs the Library sidebar entry point (library-spec.md D-3): every workspace the caller can browse, as a top-level node. Drilling into one node scopes subsequent Library calls to that workspace via {workspace_id} — see GET /library/{workspace_id}/entries.
`,
    requestFormat: "json",
    response: z.array(LibraryWorkspaceNode),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/mail/attachment-preview-token",
    alias: "mintMailAttachmentPreview",
    description: `Mints the temporary attachment-preview credential (ADR-20261001 &quot;Temporary preview mint (F1)&quot; row; mail-live-access-landing-order register rows 5/8 — the preview-versus-download wire split, correction I-05). Session-authenticated and STAYS in the API namespace, like the HTML preview mint; the byte serving route is the token-only non-API preview-purpose endpoint named by the response&#x27;s content_source.byte_url (the serving-prefix family is deliberately not enumerated as operations in this document — §2.3a, Library serving-prefix precedent). Minting is metadata-only: it creates no file, retains no bytes and writes nothing to disk — the grant holds authorization/reference metadata only, and every byte read is a fresh request-scoped fetch through the preview-purpose endpoint (inline disposition, Cache-Control: no-store, the 25 MiB actual-decoded-byte cap enforced BEFORE any success state is committed; a mid-transfer size or decode failure aborts with a visible typed error, so a truncated stream can never render as a completed preview). This is the ONE live-IMAP fetch of the Open flow: only the selected part is fetched (part-specific PEEK — flags unchanged), never the whole message or an unrelated part. The grant dies on view exit, expiry, revoke and panel close. This mint is NEVER the browser-Download path — that remains getMailAttachment&#x27;s exclusive role.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: MailAttachmentPreviewRequest,
      },
    ],
    response: MailAttachmentPreviewResponse,
    errors: [
      {
        status: 400,
        description: `Validation failure — unknown folder slug, malformed message_ref or part index.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Workspace, agent, mailbox pair, message, or attachment part not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Stale reference — the typed MailStaleReferenceError body (code&#x3D;stale_reference): the message_ref failed its epoch/pair/generation validation on the lease that would serve the preview fetch (correction I-03).
`,
        schema: MailStaleReferenceError,
      },
      {
        status: 413,
        description: `The part exceeds the 25 MiB actual-decoded-byte preview cap — the larger-file path is the browser Download (getMailAttachment), never a truncated preview.
`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
      {
        status: 502,
        description: `Upstream mail failure during the mint&#x27;s one part fetch — sanitized error class in the body&#x27;s code field (MC-8).
`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Not dialed: code&#x3D;backoff or code&#x3D;busy (same semantics as the read paths), with the optional typed reason field.
`,
        schema: MailUnavailableError,
      },
    ],
  },
  {
    method: "delete",
    path: "/mail/attachment-preview-token/:previewId",
    alias: "revokeMailAttachmentPreview",
    description: `Revokes one metadata-only preview grant (ADR-20261001 F1 lifecycle table: &quot;Back, Close, another attachment/message, workspace navigation, Mail/Library panel close or logout — revoke its source token&quot;). After a successful revoke the preview-purpose byte endpoint answers 404 only — expired/unknown/revoked are deliberately indistinguishable (MC-43/MC-45 convention). Revoking an unknown or already-expired grant is 404, not an error the client must distinguish; bounded token expiry remains the backstop when a close could not be delivered. The SPA calls this on every temporary-view exit path; a late mint&#x27;s grant is discarded and revoked, never rendered.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "previewId",
        type: "Path",
        schema: z.string().min(1),
      },
    ],
    response: OperationResult,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Unknown or expired grant identifier.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/mail/html-preview-token",
    alias: "mintMailHtmlPreviewToken",
    description: `Mints the mail HTML-preview credential (email-mail-view-spec §2.3, security sign-off C1) — session-authenticated and STAYS in the API namespace; the serve routes moved to the token-only non-API /mail-preview/ prefix (§2.3a) and are deliberately NOT in this document (Library serving-prefix precedent): /mail-preview/html/{token} serves the sanitized sandboxed HTML body with the MC-10 normative header set; /mail-preview/part/{token}/{index} serves one inline cid: image part within the same token scope; /mail-preview/img/{token}/{index} is the &quot;Load images&quot; proxy (D17/MC-10(6)) — https-only, private/ loopback refused at dial time, zero redirects, ≤ 5 MiB, image/* only, store-recorded URLs only (MC-41). Serve routes answer 404 only — expired/unknown/revoked deliberately indistinguishable, no frame-ancestors, no X-Frame-Options (MC-43/MC-45); the no-redirect tripwire covers the whole prefix (MC-10(1), T62).

This mint is the ONE live-IMAP fetch of the preview flow: the message is fetched once (BODY.PEEK), sanitized, and its body plus inline parts and the load_remote remote-image URL list are held in the in-memory token store for the TTL — the serve routes never dial IMAP (round-2 MAJ-008.3). Sanitize → store → serve ordering (MC-10(5)). 256 KB served-body cap (MC-10(7)). Rate-limited by a dedicated per-IP limiter (MC-44) — 10 req/min, 429 with Retry-After, zero IMAP dials for the refused call.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: MailHtmlPreviewTokenRequest,
      },
    ],
    response: MailHtmlPreviewTokenResponse,
    errors: [
      {
        status: 400,
        description: `Validation failure — unknown folder slug or malformed message_ref.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Workspace, agent, mailbox pair, or message not found.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
      {
        status: 502,
        description: `Upstream mail failure during the mint&#x27;s one IMAP fetch — sanitized error class in the body&#x27;s code field (MC-8).
`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/mail/signature-preview-token",
    alias: "mintMailSignaturePreviewToken",
    description: `Mints the signature live-preview credential (email-mail-view-spec §16 Signature editor row, security sign-off MC-10 posture) — session-authenticated and STAYS in the API namespace; the SPA frames the served result through the existing token-only non-API /mail-preview/ prefix: /mail-preview/html/{token} serves the sanitized sandboxed signature HTML with the MC-10 normative header set (zero new serve surface; /mail-preview/img/{token}/{index} proxies the signature&#x27;s https images under the same MC-41 rules).
Unlike the message HTML-preview mint, this mint NEVER dials IMAP — the request carries no workspace/agent/folder/ref, only the signature HTML itself. The HTML is sanitized AT MINT (MC-10(5) named-sanitizer discipline: strip meta/base/forms/scripts/event handlers, harden anchors; the signature policy keeps inline style, tables and https+data images per FR-003). The mint NEVER PERSISTS: the sanitized HTML lives only in the in-memory token store for the TTL and dies with the token (logout revocation or expiry). Storage sanitization stays the draft PUT&#x27;s job. Token hygiene: 2-minute named MailSignaturePreviewTokenTTL, REPLACE-ON-MINT — a session holds at most one live signature token (a new mint revokes the session&#x27;s previous signature token; message-preview tokens keep their separate cap-8-refuses hygiene). Rate-limited by a dedicated per-IP limiter (MC-44) — 60 req/min, 429 with Retry-After.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: z.object({ signature_html: z.string().min(1).max(16384) }),
      },
    ],
    response: MailSignaturePreviewTokenResponse,
    errors: [
      {
        status: 400,
        description: `Validation failure — the signature HTML is outside its MC-1 bound (empty, or over the 16384-character maximum).
`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/mailboxes",
    alias: "listMailboxes",
    description: `Returns every configured mailbox account (one per (agent, workspace) pair). The mailbox password is never returned; each entry&#x27;s &#x60;configured&#x60; flag reports whether a password is on file in the credential store. An empty list means no mailbox is configured — this endpoint never 404s, so the SPA can show mailbox status without per-agent probe requests.
`,
    requestFormat: "json",
    response: MailboxListResponse,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/mailboxes/cleanup",
    alias: "retryMailboxCleanup",
    description: `Separately authorized Retry-cleanup operation for a mailbox removal that ended removed_cleanup_pending (ADR-20261001 &quot;Removal with incomplete cleanup&quot; row; mail-live-access-landing-order register rows 5/22 — W0 is the single publisher). Keyed ONLY by the opaque cleanup_intent — it keeps working after the mailbox&#x27;s config row is gone, because the intent is the sole address of the pending cleanup. Never reports success for a logged unlink failure: the truthful outcome discrimination (removed versus removed_cleanup_pending) returns again. An unknown, expired or already-completed intent is 404. The pair stays disabled and acquires nothing until this returns removed.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: z.object({ cleanup_intent: z.string().min(1) }),
      },
    ],
    response: MailboxRemovalResult,
    errors: [
      {
        status: 400,
        description: `Malformed body.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Unknown, expired or already-completed cleanup intent.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/mcp-servers",
    alias: "listMcpServers",
    description: `Returns all configured MCP servers and their connection status. missing_secrets names the secrets a server needs that are not set (names only).`,
    requestFormat: "json",
    response: z.array(McpServer),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/mcp-servers",
    alias: "addMcpServer",
    description: `Adds a new MCP server to the gateway config.`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: McpServerCreate,
      },
    ],
    response: McpServer,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `dev_mode_bypass is active (RequireNotBypass guard).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "delete",
    path: "/mcp-servers/:id",
    alias: "deleteMcpServer",
    description: `Removes an MCP server from the gateway config.`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "cleanup_only",
        type: "Query",
        schema: z.boolean().optional(),
      },
    ],
    response: z
      .object({ status: z.literal("removed"), id: z.string() })
      .passthrough(),
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Only with &#x60;cleanup_only&#x60;. A server with this name is configured, for example because it was added again. Nothing was changed. Code &#x60;mcp_server_configured&#x60;.
`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `The removal could not be saved, or it was saved but something is left to do. The second case has the code &#x60;mcp_server_removal_unfinished&#x60;, and its message says what is left. Repeating the request with &#x60;cleanup_only&#x60; tries that again, as long as the gateway was not restarted. A request with &#x60;cleanup_only&#x60; also answers this code when the settings cannot be read; nothing was changed then.
`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `dev_mode_bypass is active (RequireNotBypass guard).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "patch",
    path: "/mcp-servers/:id",
    alias: "patchMcpServer",
    description: `Partially updates an MCP server config (enable/disable toggle, endpoint, env, headers, env_file). Omitted fields are preserved.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: McpServerUpdate,
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: McpServer,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `dev_mode_bypass is active (RequireNotBypass guard).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/mcp-servers/:id/test",
    alias: "testMcpServer",
    description: `Attempts an on-demand connection to the configured MCP server and reports whether it succeeded and which tools it exposes. Does not change any state (the probe connection is closed immediately).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: McpServerTestResponse,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `dev_mode_bypass is active (RequireNotBypass guard).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/mcp-servers/:id/tools",
    alias: "listMcpServerTools",
    description: `Returns the list of tool names exposed by a specific MCP server.`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: McpServerToolsResponse,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/media/:ref_id",
    alias: "serveMedia",
    description: `Resolves a media:// URI (e.g. media://abc123) and streams the underlying file with the correct Content-Type. Used by the chat UI to display screenshots and other agent-generated media. Returns 403 if path traversal is detected in ref_id, 404 if the ref is unknown.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "ref_id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: z.void(),
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Forbidden — invalid or path-traversal ref_id.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Media store not available.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/media/workspace/:workspace_id/:media_id",
    alias: "serveWorkspaceMediaFile",
    description: `Resolves a media://workspace/&lt;workspace_id&gt;/&lt;media_id&gt; ref through the owning workspace&#x27;s media library and streams the underlying file with the correct Content-Type (FR-028). The split path shape keeps the workspace and media IDs independently validated while preserving the opaque ref for resolution. Returns 403 if the caller is not scoped to the owning workspace, 404 if the ref is unknown or no workspace library is available for it, and 500 if the workspace library exists but could not be opened (a genuine backend failure, distinct from a routine absent ref) or if the entry is stranded (manifest present, bytes quarantined — a server-side data-integrity fault).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "workspace_id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "media_id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: z.void(),
    errors: [
      {
        status: 400,
        description: `Bad request — invalid workspace_id or media_id.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Forbidden — caller workspace does not own this media ref.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Media store not available.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/notification-preferences",
    alias: "getNotificationPreferences",
    description: `The catalogue (read-only, every kind this server produces), the global switches and the per-workspace overrides (notifications spec §7.3, §9.1).
`,
    requestFormat: "json",
    response: NotificationPreferences,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "patch",
    path: "/notification-preferences",
    alias: "updateNotificationPreferences",
    description: `Field-level partial update guarded by &#x60;base_revision&#x60; (notifications spec §9.2). Any 400 rejects the whole update.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: NotificationPreferencesUpdate,
      },
    ],
    response: NotificationPreferences,
    errors: [
      {
        status: 400,
        description: `The update was rejected and nothing was written. &#x60;code&#x60; is one of &#x60;unknown_notification_kind&#x60;, &#x60;notification_switch_locked&#x60;, &#x60;system_wide_kind_global_only&#x60; or &#x60;unknown_workspace&#x60;. &#x60;unknown_notification_kind&#x60; also answers a kind that is absent from this server&#x27;s catalogue (the one GET returns), even when the NotificationKind enum lists it.
`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `&#x60;preferences_changed&#x60; (stale &#x60;base_revision&#x60;; &#x60;current&#x60; carries the current preferences) or &#x60;preferences_unreadable&#x60; (the stored file could not be read and &#x60;replace_unreadable&#x60; was not true). Nothing was written.
`,
        schema: NotificationPreferencesConflict,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/notifications",
    alias: "listNotifications",
    description: `A snapshot of the caller&#x27;s notification centre: each id once, plus the store revision at read time (notifications spec §7.1, §8.4).
`,
    requestFormat: "json",
    response: NotificationList,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "delete",
    path: "/notifications",
    alias: "clearNotifications",
    description: `Removes every entry of the caller, waiting Needs-you entries included (D80) — clearing never approves, denies or cancels a request. One store change, pushed as one &#x60;notification_cleared&#x60; frame with all its ids (notifications spec §7.2, §7.3). 500 with code &#x60;notification_store_unwritable&#x60; when the file could not be written: nothing is removed and nothing is pushed.
`,
    requestFormat: "json",
    response: z.void(),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `&#x60;notification_store_unwritable&#x60; — the notification file could not be written; nothing was removed or pushed.
`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "delete",
    path: "/notifications/:id",
    alias: "deleteNotification",
    description: `Removes one entry. A waiting Needs-you entry may be deleted (D80) — there is no 409, and deleting never approves, denies or cancels the request. The removal is pushed as &#x60;notification_deleted&#x60; (notifications spec §7.2, §7.3).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: z.void(),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `&#x60;notification_store_unwritable&#x60; — the removal could not be written; nothing was removed or pushed.
`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/notifications/:id/read",
    alias: "markNotificationRead",
    description: `The change is pushed to every connection of the caller (FR-007). 404 when the caller has no entry with this id. 500 with code &#x60;notification_store_unwritable&#x60; when the file could not be written: nothing is marked read and nothing is pushed.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: z.void(),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `&#x60;notification_store_unwritable&#x60; — the read state could not be written; nothing was marked read or pushed.
`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/notifications/read-all",
    alias: "markAllNotificationsRead",
    description: `Each change is pushed to every connection of the caller (FR-007). 500 with code &#x60;notification_store_unwritable&#x60; when the file could not be written: nothing is marked read and nothing is pushed.
`,
    requestFormat: "json",
    response: z.void(),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `&#x60;notification_store_unwritable&#x60; — the notification file could not be written; nothing was marked read or pushed.
`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/onboarding/complete",
    alias: "completeOnboarding",
    description: `AUTHENTICATED. Onboarding runs AFTER sign-in (ADR-0008 rulings 1 and 2): the caller already holds the session the platform issued, so this endpoint requires it and returns 401 without it. It mints no credential of any kind — no account is created, no password is hashed, no bearer token and no cookie is issued, and the request body carries no &#x60;admin&#x60; block (a body that still carries one is rejected 400 by the strict decode). Two-phase commit: probes the submitted provider API key against the real provider (a billable upstream call, same validator as PUT /providers/{id}), then writes the LLM provider config and the default model to config.json atomically, then marks onboarding complete in state.json. Returns 400 when the provider confirms the key is wrong (invalid_key) — nothing is persisted and the request may be retried with a corrected key. A key the provider could not verify for any other reason (unreachable, no credit, regionally restricted, or no endpoint to probe) does NOT block: onboarding still completes and the response&#x27;s &#x60;warning&#x60; field explains what could not be checked, because a flaky network must not make the product unusable on first run. Returns 409 when onboarding is already complete — the instance is set up and providers are managed through PUT /providers/{id} from then on. The owner recorded in the audit record (onboarding.admin_created) is the authenticated account, never a value from the body. Rate-limited: 3 requests per IP per minute — a probe can take up to ~25s (model-catalog fetch + completion probe), so a mistyped key costs real wall-clock time before the caller can retry. Returns 422 when a custom endpoint&#x27;s base URL is refused by the address (SSRF) guard.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: OnboardingCompleteRequest,
      },
    ],
    response: OnboardingCompleteResponse,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Conflict — e.g. resource already exists.`,
        schema: ErrorResponse,
      },
      {
        status: 422,
        description: `Validation failed — semantically invalid input.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Service unavailable — e.g. credential store locked.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/onboarding/probe-provider",
    alias: "probeProvider",
    description: `Non-persistent probe: accepts an API key in the request body, tests it against the provider&#x27;s /models endpoint, and returns the model list. Nothing is written to disk. CSRF-exempt. Available only while the pre-auth onboarding window is open, and it returns 409 whenever that window is closed - onboarding already complete, the onboarding state unreadable, the config unreadable, or the instance already having an authentication authority (a configured user or OMNIPUS_BEARER_TOKEN). The refusal is 409 rather than 401 for every one of those reasons, including for an authenticated admin: once the window is closed no credential makes this call legal, and the standard PUT /providers/{id} + GET /providers flow replaces it. The refusal body is identical across reasons; the specific reason is recorded in the audit log. With auth sign_in the probe spends one real, billed vendor completion using the operator&#x27;s own saved login, which is why the window must close on uncertainty. Rate-limited: 3 requests per minute per IP (shared with /onboarding/complete) -&gt; 429.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: ProbeProviderRequest,
      },
    ],
    response: ProbeProviderResponse,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Conflict — e.g. resource already exists.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/packages/catalog",
    alias: "getPackageCatalog",
    description: `Returns every export scope and every planned kind of item (kinds and options not built yet are listed with available false and a plain reason), the items of this install that can be chosen (built-in items are not listed; an item that cannot be exported has exportable false and a plain reason, and lists the items it uses in requires), and the Include options for owned parts. Names and plain text only; never a secret, a path or a value. Writes nothing. Local mode only; refused while developer bypass mode is on.
`,
    requestFormat: "json",
    response: PackageCatalog,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed (only GET).`,
        schema: ErrorResponse,
      },
      {
        status: 501,
        description: `Not built yet in this build (not_built).`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Developer bypass mode is on.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/packages/export",
    alias: "exportPackage",
    description: `Packs 1 to 500 user-created agents (each its cleaned record, SOUL.md and, when present, AGENT.md) into one format 2 zstd-compressed tar whose first entry is manifest.json; agents are ordered by name with letter case ignored, then source ID. Built-in agents are refused. Stored credentials, keys, tokens and config.json are never read; SOUL.md and AGENT.md are copied as they are. The bundle is built in full before any byte is sent; a bundle over the bundle size limit (details.limit_bytes) is refused (export_too_large) before the audit entry. A refusal about one agent names it in details.agent_id. Local mode only; refused while developer bypass mode is on. One audit entry per export; if it cannot be written the export is refused and no bytes are sent. Landing 1 (epic #1094): scope agents, pick, workspace or everything; roots and exclude name items of any exportable kind (PackageElementRef), types turns on owned parts (memory, knowledge, files), and exclude always wins over an item pulled in as a dependency. The page sends the review&#x27;s plan_id; when the selection no longer resolves to the reviewed shape the export is refused with 409 plan_stale. The page downloads through GET /packages/export/plan/{plan_id}/file; this operation stays for the command line.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: PackageExportRequest,
      },
    ],
    response: z.void(),
    errors: [
      {
        status: 400,
        description: `The selection is invalid (export_selection_invalid with details.reason, for example no_roots, too_many_agents above 500, duplicate_root or too_many_roots).`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Agent not found (agent_not_found).`,
        schema: ErrorResponse,
      },
      {
        status: 413,
        description: `JSON body over 1 MiB.`,
        schema: ErrorResponse,
      },
      {
        status: 422,
        description: `An agent cannot be exported (core_agent_not_exportable, agent_prompt_missing, element_not_creatable, agent_file_unreadable; details.agent_id names it), or the bundle would be over the bundle size limit (export_too_large, details.limit_bytes).`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `The audit entry could not be written (audit_failed); no bytes were sent.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Developer bypass mode is on.`,
        schema: ErrorResponse,
      },
      {
        status: 507,
        description: `Not enough free disk space (insufficient_disk; details.needed_bytes, details.free_bytes). Nothing was written.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/packages/export/plan",
    alias: "createPackageExportPlan",
    description: `Runs the same capture, cleaning and refusals as POST /packages/export for 1 to 500 agents without building the bundle, and keeps the review in memory for 30 minutes (at most 32 reviews; adding one more drops expired reviews first, then the oldest). Writes nothing to the data folder, writes no audit entry and uses no upload slot. The review never carries a removed value, only names. Reviews do not survive a gateway restart. Local mode only; refused while developer bypass mode is on. Landing 1 (epic #1094): scope agents, pick, workspace or everything; roots and exclude name items of any exportable kind (PackageElementRef), types turns on owned parts (memory, knowledge, files), and exclude always wins over an item pulled in as a dependency. The review lists every item of every kind in items (elements stays agents only).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: PackageExportPlanRequest,
      },
    ],
    response: PackageExportPlan,
    errors: [
      {
        status: 400,
        description: `The selection is invalid (export_selection_invalid with details.reason, for example no_roots, too_many_agents above 500, duplicate_root or too_many_roots), the body is not valid JSON, or it has an unknown property.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Agent not found (agent_not_found).`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed (only POST).`,
        schema: ErrorResponse,
      },
      {
        status: 413,
        description: `JSON body over 1 MiB.`,
        schema: ErrorResponse,
      },
      {
        status: 422,
        description: `An agent cannot be exported; the same code the export gives (core_agent_not_exportable, agent_prompt_missing, element_not_creatable, agent_file_unreadable; details.agent_id names it).`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Developer bypass mode is on.`,
        schema: ErrorResponse,
      },
      {
        status: 507,
        description: `Not enough free disk space (insufficient_disk; details.needed_bytes, details.free_bytes). Nothing was written.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/packages/export/plan/:plan_id",
    alias: "getPackageExportPlan",
    description: `Returns the stored review unchanged while now is before its expires_at. Does not capture the agent again. An unknown, malformed or expired ID, or any ID after a gateway restart, answers 404 plan_not_found. Local mode only; refused while developer bypass mode is on.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "plan_id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: PackageExportPlan,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Review unknown, malformed or expired (plan_not_found).`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed (only GET).`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Developer bypass mode is on.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/packages/export/plan/:plan_id/file",
    alias: "downloadPackageExport",
    description: `Builds and streams the bundle of the review plan_id as an attachment (a plain download link; the page re-reads the review before handing over the link). When the selection no longer resolves to the reviewed shape the download is refused with 409 plan_stale; review again. Same refusals, size limit and audit entry as POST /packages/export. Local mode only; refused while developer bypass mode is on.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "plan_id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: z.void(),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `An item of the review was removed (agent_not_found and the kind&#x27;s not-found codes).`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed (only GET).`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `The review is unknown, malformed or expired, or the selection changed since the review (plan_stale; base r5 K27).`,
        schema: ErrorResponse,
      },
      {
        status: 422,
        description: `An item cannot be exported (the export&#x27;s 422 codes) or the bundle would be too large (export_too_large).`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `The audit entry could not be written (audit_failed); no bytes were sent.`,
        schema: ErrorResponse,
      },
      {
        status: 501,
        description: `Not built yet in this build (not_built).`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Developer bypass mode is on.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/packages/import",
    alias: "uploadPackage",
    description: `Copies the whole body (at most the upload limit) into a staging folder, then runs every format check (bounded zstd decoding, manifest, checksums, entry paths and types, agent layout) and a dry run of the create rules. Nothing outside the staging folder, staging maintenance and the audit log is changed. The preview is provisional; the staging expires 30 minutes after it became ready. At most 5 stagings are kept at once. Readers accept formats 1, 2 and 3. An element of a kind this install does not import is skipped (skipped_elements, reason type_not_supported) unless it is owned by another element, which refuses the upload (element_type_not_supported); an MCP server list over the limit is refused (too_many_connectors), more elements of one kind than it allows are refused (too_many_elements), and a staged file that no longer matches its manifest size or checksum is refused (payload_changed).
`,
    requestFormat: "binary",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: z.instanceof(File),
      },
    ],
    response: PackageImportPreview,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `All 5 upload slots are taken (too_many_staged_imports).`,
        schema: ErrorResponse,
      },
      {
        status: 413,
        description: `Body over the upload limit, or a decoded size limit was passed (package_too_large, details.limit).`,
        schema: ErrorResponse,
      },
      {
        status: 422,
        description: `The package was refused (not_a_package, package_too_new, element_schema_too_new, package_too_large with details.limit window, checksum_mismatch, manifest_mismatch, unsafe_path, unsafe_entry_type, no_supported_element, too_many_agents (more than 50 agents; details.count, details.limit), element_type_not_supported, invalid_element, element_not_creatable, external_worker_not_supported_yet).`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Developer bypass mode is on.`,
        schema: ErrorResponse,
      },
      {
        status: 507,
        description: `Not enough free disk space (insufficient_disk; details.needed_bytes, details.free_bytes). Nothing was written.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/packages/import/:staging_id",
    alias: "getPackageImport",
    description: `Returns the state of one import from its journal (I33), so a reload or a lost answer can show the result and whether &quot;Undo this import&quot; is still offered (undo_until, 7 days after the import, founder Q139). Never sends or repeats an apply. Writes nothing. Local mode only; refused while developer bypass mode is on.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "staging_id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: PackageImportState,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Unknown upload or import (staging_not_found).`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed (GET and DELETE on this path).`,
        schema: ErrorResponse,
      },
      {
        status: 501,
        description: `Not built yet in this build (not_built).`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Developer bypass mode is on.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "delete",
    path: "/packages/import/:staging_id",
    alias: "cancelPackageImport",
    description: `Cancels a staged upload that is ready and has not been applied, in one step under the staging registry lock that the apply also takes. A ready upload (expired or not) has its folder removed and its slot freed (204). If the folder cannot be removed, the upload is marked cancelled: it can never be applied and holds no slot, and removal is attempted again by the next upload&#x27;s clean-up or a repeated cancel (500 staging_cleanup_failed). An upload being received, being applied or kept for clean-up after a failed import is never touched (409 staging_busy). Not audited (no data enters or leaves). Local mode only; refused while developer bypass mode is on.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "staging_id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: z.void(),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Staging unknown, already used or already cancelled (staging_not_found).`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed (GET and DELETE on this path; POST on /apply).`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `The upload is being received, being applied, or kept for clean-up (staging_busy); nothing was changed.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `The upload is cancelled but its folder could not be removed yet (staging_cleanup_failed); removal is attempted again at a later upload or a repeated cancel.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Developer bypass mode is on.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/packages/import/:staging_id/apply",
    alias: "applyPackageImport",
    description: `Re-runs the preview checks on the current state, then imports every agent of the package (1 to 500) in the requested mode (new only). Names and new IDs are settled before anything is written; every agent is first stored invisible, then the agents join the workspace and are published one at a time. A failure before the commit point undoes the whole import: every agent already added is removed again, newest first, with the chats, task assignments and delegation lines made with it in the meantime (import_rolled_back, details.removed_with_work); files put in an agent folder are kept. An undo that could not finish is reported with its leftovers (import_rollback_incomplete) and finished at the next gateway start. Only one apply runs at a time. Landing 1 (epic #1094): items of every kind are written in a fixed order (skills and MCP servers first, then the agents stored invisible with their memory, then workspace settings, then the agents joined and published, then workspace parts, delegation lines last); a later failure undoes every item, newest first (details.removed_items, details.failed_ref). A bundled workspace is matched by name like other items: no match adds it under its own name, one match takes the chosen mode, several matches need a pick (422 target_ambiguous). Replace and merge take the plan_digest of the preview for the same mode, decisions and listed overwrites (400 plan_digest_required when absent, 409 plan_digest_mismatch when the plan changed). No password is asked (founder, 4 Dec 2026). A target edited since the plan undoes the import (409 target_changed). Each apply outcome is written to the audit log: actor, staging and import ID, mode, affected IDs and result.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: PackageImportApplyRequest,
      },
      {
        name: "staging_id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: PackageImportResult,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Staging unknown, expired or used (staging_not_found), or the workspace is unknown (workspace_not_found).`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Another apply is running (import_in_progress), no workspace named and no default workspace (default_workspace_missing), or every name suffix is taken (name_suffix_exhausted).`,
        schema: ErrorResponse,
      },
      {
        status: 413,
        description: `JSON body over 1 MiB.`,
        schema: ErrorResponse,
      },
      {
        status: 422,
        description: `Mode replace or merge (import_mode_not_available), or the record now breaks a create rule (element_not_creatable).`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `The import failed before the commit point and was undone (import_rolled_back), or the undo could not finish (import_rollback_incomplete). For both codes details has the shape of PackageImportUndoneDetails (staging_id, removed_with_work, and for an incomplete undo leftovers, failed_step and agent_id; deferred true when the journal could not be written when the undo had to start, so the import is undone at the next start).`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Developer bypass mode is on.`,
        schema: ErrorResponse,
      },
      {
        status: 507,
        description: `Not enough free disk space (insufficient_disk; details.needed_bytes, details.free_bytes). Nothing was written.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/packages/import/:staging_id/preview",
    alias: "replanPackageImport",
    description: `Re-plans a staged upload for the given mode and per-item decisions and returns the preview of exactly that plan, with each item&#x27;s action and, for replace and merge, the existing item it acts on (target_id, target_name) or the choices when several match (target_choices), plus the plan_digest the apply must send back. Writes nothing. Local mode only; refused while developer bypass mode is on.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: PackageImportPlanRequest,
      },
      {
        name: "staging_id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: PackageImportPreview,
    errors: [
      {
        status: 400,
        description: `The body is not valid (mode or decisions).`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Staging unknown, expired or used (staging_not_found).`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed (only POST).`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `The upload is being received, applied or kept for clean-up (staging_busy).`,
        schema: ErrorResponse,
      },
      {
        status: 413,
        description: `JSON body over 1 MiB.`,
        schema: ErrorResponse,
      },
      {
        status: 422,
        description: `A decision names a target that is not allowed (target_not_allowed) or leaves a choice open or picks a target twice (target_ambiguous).`,
        schema: ErrorResponse,
      },
      {
        status: 501,
        description: `Not built yet in this build (not_built).`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Developer bypass mode is on.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/packages/import/:staging_id/undo",
    alias: "undoPackageImport",
    description: `Undo this import (founder answer Q128, 3 Dec 2026): undoes the whole committed import with the same steps as the automatic undo, newest first. Every item the import added is removed and every item it replaced or merged into is put back; an item changed after the import is kept and listed (kept_items). There is no per-item undo and no request body. No password is asked (founder, 4 Dec 2026). Each Undo outcome is written to the audit log. Only one apply or undo runs at a time. Offered for 7 days after the import (founder Q139); after that the import is unknown here (404).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "staging_id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: PackageImportUndoResult,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `The import is unknown, or older than 7 days (import_not_found).`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed (only POST).`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Another apply or undo is running (import_in_progress), or the import was already undone (import_already_undone).`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `The undo could not finish (import_rollback_incomplete; details has the shape of PackageImportUndoneDetails, with leftovers and failed_ref, and deferred true when no undo step could start). It is finished at the next gateway start. A 500 without import_rollback_incomplete means nothing was changed; Undo can be pressed again.`,
        schema: ErrorResponse,
      },
      {
        status: 501,
        description: `Not built yet in this build (not_built).`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Developer bypass mode is on.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/packages/imports",
    alias: "listPackageImports",
    description: `Lists the imports still inside the 7 days &quot;Undo this import&quot; is offered (founder Q139), newest first, read from their journals (CA ruling 3 Dec 2026, wireframe Q2), so the Import page can find a finished import and offer Undo from a new tab or another browser. Writes nothing. Local mode only; refused while developer bypass mode is on.
`,
    requestFormat: "json",
    response: PackageImportList,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed (GET only).`,
        schema: ErrorResponse,
      },
      {
        status: 501,
        description: `Not built yet in this build (not_built).`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Developer bypass mode is on.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/performance",
    alias: "getPerformanceSettings",
    description: `Returns the max-parallel-agents cap and the effective (resolved, auto-detected or explicit) value currently in use. pending_apply is present while saved settings are not in force yet (see PerformancePendingApply).
`,
    requestFormat: "json",
    response: PerformanceSettings,
    errors: [
      {
        status: 401,
        description: `Missing or invalid bearer token.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `dev_mode_bypass is active (RequireNotBypass guard).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/performance",
    alias: "updatePerformanceSettings",
    description: `Updates max_parallel_agents. An explicit value is honored exactly as given — there is no ceiling, only a floor of 1; a value is never silently lowered. Set to 0 to restore the auto-detected default (available memory / ~3.5 MB per agent, floored at 2, physically bounded around 2000). Requires a gateway restart to take effect (requires_restart: false — the semaphore is resized in-memory on PUT).
Also updates max_tool_iterations, the global tool-iteration limit (issue #904, 1–1000; out of range → 400). Only a LOWERING — a new value below the global currently in force — can rewrite agents (D20): a raise, or the current value, rewrites no agent and needs no confirmation; agents whose stored value is above the global keep it (capped and flagged). A lowering below some agents&#x27; own values lowers those agents too, but only with consent (D11): confirmed_lowering must equal — as a set keyed by agent_id, order-independent — the agents whose own value is above the new global at write time. Any difference (extra, missing or changed agent, confirmed_lowering absent while agents would be lowered, or a NON-EMPTY list on a raise — an empty or absent one on a raise is fine) is drift (D16): nothing is written and the response is 409 MaxToolIterationsLoweringConflict carrying the fresh preview. The same 409 is returned when an agent record changes (revision conflict) between the deciding check and its lowering write — the agents already lowered are rolled back first. A failure part-way through the writes rolls back the agents already lowered and leaves the global unchanged (500 ErrorResponse, code max_tool_iterations_lowering_failed, or max_tool_iterations_rollback_incomplete if a rollback also failed, with the original failure in details.cause). A failure to read the agent store while computing or checking the affected set is 500 code max_tool_iterations_agents_read_failed, nothing written. Setting the global also ends the retired environment-variable import for good (D6). A successful change reloads the agent registry so every agent&#x27;s next turn uses the new limit; the response lists the lowered agents in max_tool_iterations_lowered_agents. If the save is committed but the in-memory refresh or that reload fails, the response is 500 code performance_reload_failed with a PerformanceReloadFailedError body: the settings ARE saved on disk and nothing is rolled back, but they are not in force yet. details.stage tells how far the apply got — refresh: the in-memory configuration was NOT swapped, so GET /performance still shows the OLD values until the next configuration reload or restart; reload: the in-memory configuration was updated (GET /performance shows the NEW values) but the agent registry reload failed, so agents&#x27; next turns keep the old limits until the next reload or restart. details.changed_fields lists the settings this request changed and details.lowered_agents the agents it lowered (GET /performance does not carry them). A registry reload whose rebuild itself fails (not only one that cannot start or times out) is the reload stage too. After any performance_reload_failed answer, GET /performance (and every later PUT response) carries pending_apply until a later refresh AND registry reload both succeed; while it is set, a later PUT always reloads the agent registry, whatever fields it changes.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: PerformanceSettingsUpdate,
      },
    ],
    response: PerformanceSettings,
    errors: [
      {
        status: 400,
        description: `Invalid value.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Lowering drift (issue #904, D16) — the agents the new global limit would lower differ from confirmed_lowering, or an agent record changed mid-write (revision conflict; agents already lowered were rolled back). Nothing was written; the body carries the fresh preview.
`,
        schema: MaxToolIterationsLoweringConflict,
      },
      {
        status: 500,
        description: `Server-side failure. code tells them apart: max_tool_iterations_agents_read_failed (the agent store could not be read; nothing written), max_tool_iterations_lowering_failed (a write failed; everything rolled back, nothing changed), max_tool_iterations_rollback_incomplete (a write failed and some agents could not be restored — the error names them; details.cause carries the original failure; the global is unchanged), performance_reload_failed (the settings ARE saved — config.json and any lowered agents are written, nothing is rolled back — but not in force yet; the body is a PerformanceReloadFailedError whose details carry stage (refresh: in-memory config not swapped, GET still shows the old values; reload: in-memory config updated, registry reload failed), changed_fields and lowered_agents). Any other failure to write config.json carries no code.
`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `dev_mode_bypass is active (RequireNotBypass guard).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/performance/max-tool-iterations/preview",
    alias: "previewMaxToolIterationsLowering",
    description: `Read-only (issue #904, tool-iteration-limit spec D11). Lists the agents whose own tool-iteration limit is strictly above &#x60;value&#x60; and would therefore be lowered to it if the global limit were set to &#x60;value&#x60;. A &#x60;value&#x60; at or above the global limit currently in force is a raise, which never rewrites an agent (D20): the list is empty. Nothing is written and no step-up token is needed (the PUT /performance that applies the change consumes it). Same access gate as GET /performance.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "value",
        type: "Query",
        schema: z.number().int().gte(1).lte(1000),
      },
    ],
    response: MaxToolIterationsLoweringPreview,
    errors: [
      {
        status: 400,
        description: `Missing, non-integer or out-of-range value.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Missing or invalid bearer token.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `The agent store could not be read (code max_tool_iterations_agents_read_failed).
`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `dev_mode_bypass is active (RequireNotBypass guard).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/plans/:id",
    alias: "getPlan",
    description: `Returns a single plan with &#x60;progress&#x60;/&#x60;plan_phase&#x60;/&#x60;failed_reason&#x60; server-computed read-time (ADR-049 D1).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: Plan,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/plans/:id",
    alias: "updatePlan",
    description: `Partially updates plan fields (PATCH semantics — only provided fields change). &#x60;state&#x60; drives the canonical 5-value state machine; illegal transitions are rejected 400. Use POST /plans/{id}/approve for the tiered-DoD-checked draft-&gt;approved transition rather than setting &#x60;state&#x60; directly here (this endpoint applies &#x60;plan.ValidateStateTransition&#x60; with no DoD/criteria gating).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: PlanUpdateRequest,
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: Plan,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "delete",
    path: "/plans/:id",
    alias: "deletePlan",
    description: `Deletes a plan by ID. A &#x60;running&#x60; plan cannot be deleted (409) — stop it first via POST /plans/{id}/stop. Deleting a non-running plan clears &#x60;plan_id&#x60; on its member tasks (best-effort, SD-A5).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: z.void(),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Conflict — e.g. resource already exists.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/plans/:id/approve",
    alias: "approvePlan",
    description: `Transitions a &#x60;draft&#x60; plan to &#x60;approved&#x60; (ADR-049 D1/D5, Round-1 Grill Reconciliation R1). Runs the tiered Definition-of-Done check (strict for agent-authored plans, soft for human/UI-authored plans) and the UNCONDITIONAL member-task-criteria gate (FR-084 — every member task must carry &gt;&#x3D;1 criterion in every tier). On success the single plan-engine instance auto-advances &#x60;approved&#x60; -&gt; &#x60;running&#x60; on its next tick and begins dispatch — there is no separate &quot;start&quot; action.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: Plan,
    errors: [
      {
        status: 400,
        description: `Approval rejected — either a plan-level gate (not in draft state, or a strict-tier plan with an empty Definition of Done) or the unconditional per-task criteria gate.
`,
        schema: PlanApproveError,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/plans/:id/restart",
    alias: "restartPlan",
    description: `Restarts a plan previously stopped by the user (&#x60;state: failed&#x60;, &#x60;failed_reason: stopped_by_user&#x60;) — the Play route (ADR-052 FR-026). Resets every non-&#x60;done&#x60; member task to &#x60;next&#x60;/&#x60;blocked&#x60; with &#x60;attempt_count&#x60; reset to 0, resets the plan&#x27;s &#x60;judge_rounds&#x60; to 0, preserves &#x60;done&#x60; members and their evidence, clears &#x60;failed_reason&#x60;, and transitions the plan to &#x60;approved&#x60; (NOT directly to &#x60;running&#x60;) via a store-level reason-aware guard that permits only &#x60;failed[stopped_by_user] -&gt; approved&#x60; — the engine then promotes &#x60;approved -&gt; running&#x60; under the global active-loop cap on its next tick, exactly like a first execute (restarting straight to &#x60;running&#x60; would skip cap admission). Rejected 409 when the plan is not &#x60;failed&#x60;, or its &#x60;failed_reason&#x60; is not &#x60;stopped_by_user&#x60; (e.g. &#x60;judge_rounds_exhausted&#x60; or &#x60;idle_expired&#x60; are not restartable — no Play offered for those). Rejected 400 on a malformed request.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: Plan,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Conflict — e.g. resource already exists.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/plans/:id/stop",
    alias: "stopPlan",
    description: `Transitions a &#x60;running&#x60; plan to &#x60;failed&#x60; with &#x60;failed_reason: stopped_by_user&#x60; (ADR-049 D4, SD-C5 — Stop/Clear may be optimistic client-side, as this cannot validation-fail). Rejected 400 when the plan is not currently &#x60;running&#x60;.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: Plan,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/preview/:agent_id/:token/:path",
    alias: "getPreview",
    description: `Serves static files or proxies dev-server requests for the given agent and token. No bearer authentication required — the path token IS the credential (FR-023). Served on the MAIN gateway listener at the /preview/ path prefix (ADR-044) — there is no separate preview listener/port/origin. Gated by the live gateway.preview_enabled flag: when disabled the endpoint returns 404 with no restart required. Unknown or expired tokens return 404. All HTTP methods are proxied (previewed apps may POST). Static files: path-traversal guard, MIME detection, buffered/streaming. Dev-server: reverse-proxied to loopback port with CSP injection; the proxy strips inbound Cookie/Authorization and neutralizes reserved Set-Cookie so a previewed app cannot read or plant the gateway session/CSRF cookies.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "agent_id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "token",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "path",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: z.void(),
    errors: [
      {
        status: 400,
        description: `Malformed URL.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Token does not match the agent.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Token not found or expired.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/programs",
    alias: "listPrograms",
    description: `Spec cli-credentials FR-002 (S1). Presets and custom entries with their value-free connection state. Signed-in person&#x27;s browser session only.
`,
    requestFormat: "json",
    response: ProgramList,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Service unavailable — e.g. credential store locked.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/programs",
    alias: "createProgram",
    description: `Spec cli-credentials FR-019 (S1), dataset D-2. At most 32 custom entries. Signed-in person&#x27;s browser session only.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: ProgramCustomRequest,
      },
    ],
    response: ProgramEntry,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Conflict — e.g. resource already exists.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/programs/:id",
    alias: "updateProgram",
    description: `Spec cli-credentials FR-019, FR-042 (S1). Requires &#x60;revision&#x60;; a stale revision or a git-host conflict for an agent the entry is on for answers 409. Presets answer 422.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: ProgramCustomRequest,
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: ProgramEntry,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Conflict — e.g. resource already exists.`,
        schema: ErrorResponse,
      },
      {
        status: 422,
        description: `Validation failed — semantically invalid input.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "delete",
    path: "/programs/:id",
    alias: "deleteProgram",
    description: `Spec cli-credentials FR-019 (S1). Refused 409 while the entry is on for an agent (the message names the agent); presets answer 422.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: z.void(),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Conflict — e.g. resource already exists.`,
        schema: ErrorResponse,
      },
      {
        status: 422,
        description: `Validation failed — semantically invalid input.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/programs/:id/check",
    alias: "recheckProgram",
    description: `Spec cli-credentials FR-023, FR-047 (S1). Supersedes a running check; the generation is unchanged.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: ProgramEntry,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Conflict — e.g. resource already exists.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/programs/:id/credential",
    alias: "saveProgramCredential",
    description: `Spec cli-credentials FR-003, FR-004, FR-006, FR-043 (S1). Answers the entry in &#x60;checking&#x60; with the new generation. A body over 65,536 bytes answers 413; a failed save keeps the previous token (500).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: ProgramCredentialRequest,
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: ProgramEntry,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Conflict — e.g. resource already exists.`,
        schema: ErrorResponse,
      },
      {
        status: 413,
        description: `Body larger than 65,536 bytes.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Service unavailable — e.g. credential store locked.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "delete",
    path: "/programs/:id/credential",
    alias: "disconnectProgram",
    description: `Spec cli-credentials FR-023 (S1). Increments the generation; agent switches stay on.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: ProgramEntry,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Service unavailable — e.g. credential store locked.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/programs/settings",
    alias: "updateProgramSettings",
    description: `Spec cli-credentials FR-009 (S1). Independent work follows this setting (founder Q1 &#x3D; A). Signed-in person&#x27;s browser session only.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: ProgramSettingsUpdate,
      },
    ],
    response: ProgramList,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Conflict — e.g. resource already exists.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/providers",
    alias: "listProviders",
    description: `Returns all configured LLM providers with connection status and available model list.
Model lists are fetched live from each provider&#x27;s upstream /models endpoint when an API key is present.

Requires authentication. The one exception is ADR-068 FR-050&#x27;s pre-auth window: while onboarding is incomplete AND this instance has no authentication authority yet (no configured users, no OMNIPUS_BEARER_TOKEN), an anonymous caller is answered, because there is no admin account to authenticate as. That window fails CLOSED — an unreadable or unparseable onboarding state counts as complete, not as a fresh install. Outside it an anonymous caller gets 401.

An anonymous response inside that window is REDUCED: &#x60;account_label&#x60; is never present (it is the operator&#x27;s own vendor account identifier) and &#x60;dependents&#x60; is always the empty array (it enumerates the operator&#x27;s agent roster). Both are populated only for an authenticated caller. An anonymous caller is additionally rate-limited to 60 requests/minute per IP, since each call fans out to one upstream /models fetch per configured provider.
`,
    requestFormat: "json",
    response: z.array(Provider),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/providers/:id",
    alias: "updateProvider",
    description: `Adds or updates an LLM provider entry. On new providers, api_key is required. On existing providers, api_key may be omitted to keep the current key. The API key is stored encrypted (AES-256-GCM) in credentials.json. Available before and after onboarding — while onboarding is incomplete and the instance has no authentication authority the route is reachable without a credential, so the wizard can configure a provider before an admin account exists. Rate-limited: 60 requests per minute per IP -&gt; 429. The call is synchronous through a full agent-registry rebuild. The id must be a catalog id (ADR-067 registry identity) or, when the body carries api_base + protocol (openai-compatible | anthropic), an operator-named custom row (Provider.custom: true); any other id → 400 &#x60;unknown provider &quot;&lt;id&gt;&quot;&#x60;. A tier &quot;unsupported&quot; catalog provider → 400 with its unsupported_reason. The reserved path segments &quot;catalog&quot;, &quot;default-model&quot;, &quot;image-model&quot; and &quot;image-models&quot; are dispatched to their own routes before this one and are never valid provider ids.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: ProviderUpdateRequest,
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: Provider,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 422,
        description: `api_key required for new providers.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Credential store locked.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "delete",
    path: "/providers/:id",
    alias: "deleteProvider",
    description: `Under the config lock and after recomputing dependents / backs_default (the response, not the dialog, is authoritative), runs in order: (1) clear dependents in the agent entity store (primaries cleared, fallback entries removed — never re-pointed); (2) remove the provider row; (2b) remove ContextSettings.model_overrides rows for the provider; (2c) clear agents.defaults.image_creation_model when it names the provider (dependent role &#x60;image&#x60;); (3) delete the &#x60;&lt;id&gt;_API_KEY&#x60; credential (not-found counts as success); (3b) evict the provider&#x27;s entitlement cache entry; (4) audit &#x60;provider.deleted&#x60;; (5) trigger a reload and wait. 404 when the id is not configured (the reserved literals &quot;catalog&quot;, &quot;default-model&quot;, &quot;image-model&quot; and &quot;image-models&quot; are never provider ids); 503 when the credential store is locked (before any change) or under dev-mode bypass (RequireNotBypass via the inline requireAdminAuthz wrapper); 401 with no authenticated user (no pre-onboarding exception); 409 when the provider backs the default model and no valid new_default is supplied; 400 when new_default names the same id or a provider that is not connected | signed_in. A provider that backs the default is never deleted while it backs it, so the last connected provider can never be removed. On a failed step: 500 with deleted false and a retryable state. There is no Undo and no dry run.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: ProviderDeleteRequest.optional(),
      },
      {
        name: "id",
        type: "Path",
        schema: z.string().max(64),
      },
    ],
    response: ProviderDeleteResponse,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Conflict — e.g. resource already exists.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `A deletion step failed; state is retryable.`,
        schema: ProviderDeleteResponse,
      },
      {
        status: 503,
        description: `Credential store locked, or dev-mode bypass active.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/providers/:id/entitlement",
    alias: "checkProviderEntitlement",
    description: `&quot;Check with my account&quot;: makes ONE live listing call with the provider&#x27;s stored key — openai-compatible / google → &#x60;GET {api}/models&#x60;; anthropic → &#x60;GET {api}/v1/models&#x60; with x-api-key + anthropic-version; ollama → &#x60;/api/tags&#x60; — intersects it with the served catalog and returns every catalog model annotated entitled true/false with limits &quot;known&quot;, plus models the provider returned that the catalog lacks with limits &quot;unknown&quot;. Cached for the gateway process keyed by SHA-256(providerID + &quot;:&quot; + credentialRefName) — the ref name, never the secret — and evicted on provider DELETE, on a PUT that changes the key (not on one that only bumps updated_at) and on catalog refresh. Never called at boot or on a turn. 409 for protocol cli and for custom rows (&#x60;entitlement not supported for this protocol&#x60;); 422 when no key resolves; 502 &#x60;{&quot;error&quot;:&quot;could not fetch upstream model list: status &lt;n&gt;&quot;}&#x60; on an upstream non-2xx with nothing cached. Rate-limited like /providers/{id}/test.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string().max(64),
      },
    ],
    response: EntitlementResponse,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Conflict — e.g. resource already exists.`,
        schema: ErrorResponse,
      },
      {
        status: 422,
        description: `Validation failed — semantically invalid input.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
      {
        status: 502,
        description: `Bad gateway — an upstream dependency (e.g. a skill registry) is unreachable or returned an error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/providers/:id/sign-in",
    alias: "startProviderSignIn",
    description: `Omnipus requests a device code from the vendor itself and returns the verification link, user code, and an opaque &#x60;device_auth_id&#x60; to poll (&#x60;method: device_code&#x60;, FR-044) — the vendor&#x27;s device code and any PKCE verifier never leave the gateway. (The former vendor-CLI sign-in variant was deleted with the CLI-backed providers — WU-24, founder 2026-10-14.) Returns 400 &#x60;{&quot;error&quot;:&quot;provider does not support sign-in&quot;}&#x60; when the provider&#x27;s catalog row does not list &#x60;sign_in&#x60; in &#x60;auth_methods&#x60;, and for &#x60;xai&#x60; specifically when no client id is configured. Rate-limited like the auth endpoints. Requires authentication — except inside ADR-068 FR-050&#x27;s pre-auth window: while onboarding is incomplete AND this instance has no authentication authority yet (no configured users, no OMNIPUS_BEARER_TOKEN), an anonymous caller is admitted past the authentication check too, because onboarding step 3 needs a working sign-in flow before any admin account exists to authenticate as. That window fails CLOSED — an unreadable or unparseable onboarding state counts as complete, not as a fresh install. Outside the window an unauthenticated caller gets 401 unconditionally. The route&#x27;s own authorization layer (requireAdminAuthz) enforces ONLY the dev-mode-bypass guard, not authentication, so any caller who reaches it — authenticated, or anonymous inside the pre-auth window — gets 503 under dev-mode bypass and otherwise proceeds: inside the window an anonymous caller can mint a real device code exactly as an authenticated caller could.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: SignInStartResponseDeviceCode,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `dev_mode_bypass is active (RequireNotBypass guard).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "delete",
    path: "/providers/:id/sign-in",
    alias: "signOutProvider",
    description: `Deletes the &#x60;&lt;id&gt;_OAUTH&#x60; encrypted credential entry (a missing entry is success), emits audit event &#x60;provider.signed_out&#x60;, and the row returns to &#x60;not_signed_in&#x60;. Only meaningful for &#x60;device_code&#x60; providers; any other id is a no-op success. Requires authentication — except inside ADR-068 FR-050&#x27;s pre-auth window: while onboarding is incomplete AND this instance has no authentication authority yet (no configured users, no OMNIPUS_BEARER_TOKEN), an anonymous caller is admitted past the authentication check too, for the same reason its POST sibling is (onboarding step 3 needs a working sign-in flow before any admin account exists to authenticate as). That window fails CLOSED — an unreadable or unparseable onboarding state counts as complete, not as a fresh install. Outside the window an unauthenticated caller gets 401 unconditionally. The route&#x27;s own authorization layer (requireAdminAuthz) enforces ONLY the dev-mode-bypass guard, not authentication, so any caller who reaches it — authenticated, or anonymous inside the pre-auth window — gets 503 under dev-mode bypass and otherwise proceeds: inside the window an anonymous caller can revoke another account&#x27;s vendor sign-in before any admin account exists.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: OperationResult,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `dev_mode_bypass is active (RequireNotBypass guard).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/providers/:id/sign-in/poll",
    alias: "pollProviderSignIn",
    description: `Performs at most ONE vendor poll per call for the device-code session named by &#x60;device_auth_id&#x60; (returned by a prior POST /providers/{id}/sign-in). On &#x60;signed_in&#x60; the gateway has already stored the &#x60;&lt;id&gt;_OAUTH&#x60; credential entry before responding. A device-code session expires server-side at the vendor&#x27;s &#x60;expires_at&#x60; (ceiling 15 minutes) and is single-use — an unknown or already-resolved &#x60;device_auth_id&#x60; returns 404. Never returns the vendor&#x27;s device code. Rate-limited like the auth endpoints. Requires authentication — except inside ADR-068 FR-050&#x27;s pre-auth window: while onboarding is incomplete AND this instance has no authentication authority yet (no configured users, no OMNIPUS_BEARER_TOKEN), an anonymous caller is admitted past the authentication check too, for the same reason its sibling sign-in routes are (onboarding step 3 needs a working sign-in flow before any admin account exists to authenticate as). That window fails CLOSED — an unreadable or unparseable onboarding state counts as complete, not as a fresh install. Outside the window an unauthenticated caller gets 401 unconditionally. The route&#x27;s own authorization layer (requireAdminAuthz) enforces ONLY the dev-mode-bypass guard, not authentication, so any caller who reaches it — authenticated, or anonymous inside the pre-auth window — gets 503 under dev-mode bypass and otherwise proceeds: inside the window an anonymous caller can complete another account&#x27;s device-code sign-in before any admin account exists.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: z.object({ device_auth_id: z.string().min(1).max(64) }),
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: SignInPollResponse,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `dev_mode_bypass is active (RequireNotBypass guard).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/providers/:id/sign-in/status",
    alias: "getProviderSignInStatus",
    description: `Reads the stored &#x60;&lt;id&gt;_OAUTH&#x60; entry in Omnipus&#x27;s own encrypted credential store (device_code providers: openai-chatgpt, and xai once its catalog row carries &#x60;sign_in&#x60;); &#x60;expired&#x60; means the access token is past &#x60;exp&#x60; AND a refresh attempt failed or no refresh token is available (FR-046). Maps to &#x60;not_signed_in | pending | signed_in | expired&#x60;; &#x60;pending&#x60; only while an open device-code session awaits approval. (The former vendor-CLI-file status reads were deleted with the CLI-backed model providers — WU-24, founder 2026-10-14.) Returns 400 &#x60;{&quot;error&quot;:&quot;provider does not support sign-in&quot;}&#x60; for providers without a sign-in mechanism. Requires authentication — except inside ADR-068 FR-050&#x27;s pre-auth window: while onboarding is incomplete AND this instance has no authentication authority yet (no configured users, no OMNIPUS_BEARER_TOKEN), an anonymous caller is admitted past the authentication check too, for the same reason its sibling sign-in routes are (onboarding step 3 needs a working sign-in flow before any admin account exists to authenticate as). That window fails CLOSED — an unreadable or unparseable onboarding state counts as complete, not as a fresh install. Outside the window an unauthenticated caller gets 401 unconditionally. The route&#x27;s own authorization layer (requireAdminAuthz) enforces ONLY the dev-mode-bypass guard, not authentication, so any caller who reaches it — authenticated, or anonymous inside the pre-auth window — gets 503 under dev-mode bypass and otherwise proceeds.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: SignInStatus,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `dev_mode_bypass is active (RequireNotBypass guard).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/providers/:id/test",
    alias: "testProvider",
    description: `Resolves the provider&#x27;s stored API key and probes it with ONE real upstream request (providers.ValidateKey), returning success&#x3D;false with an error message when no key is configured, when the credential ref cannot be resolved, or when the provider rejects the key. Available before and after onboarding — while onboarding is incomplete and the instance has no authentication authority the route is reachable without a credential. Rate-limited: 60 requests per minute per IP -&gt; 429.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: OperationResult,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/providers/catalog",
    alias: "getProvidersCatalog",
    description: `Returns the full schema-2.0.0 catalog document the gateway itself uses (providers with nested models, tier, protocol(s), unsupported reason, resize limits) plus the serving envelope served_from (embedded | pulled) and stale (updated_at older than 14 days). Served from a pre-serialised byte slice cached at apply time; bytes and ETag are swapped atomically as one pair. Headers: &#x60;ETag: &quot;&lt;sha256&gt;&quot;&#x60; (quoted, strong) and &#x60;Cache-Control: private, max-age&#x3D;0, must-revalidate&#x60;; no content negotiation. A request whose If-None-Match exactly matches the current quoted strong ETag gets 304 with no body; a weak (W/) or unquoted value is treated as no match (200). 503 when the catalog failed to construct at boot (never an empty 200 that looks like &quot;no providers&quot;). The SPA re-validates on Settings open and every 15 minutes. DISPATCH ORDER: &quot;catalog&quot; is a reserved path segment — this route MUST be matched before the /providers/{id} handler, and &quot;catalog&quot; is never a valid provider id. Requires authentication. The one exception is ADR-068 FR-050&#x27;s pre-auth window: while onboarding is incomplete AND this instance has no authentication authority yet (no configured users, no OMNIPUS_BEARER_TOKEN), an anonymous caller is answered, because the onboarding wizard&#x27;s provider picker needs this document before any admin account exists to authenticate as. That window fails CLOSED — an unreadable or unparseable onboarding state counts as complete, not as a fresh install. Outside it an anonymous caller gets 401. Unlike listProviders there is no response reduction inside the window: this document is public vendor metadata (provider ids, model ids, tiers, context windows) with no operator secret or account-specific field, so an anonymous and an authenticated caller receive the identical body.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "If-None-Match",
        type: "Header",
        schema: z.string().optional(),
      },
    ],
    response: ProvidersCatalog,
    errors: [
      {
        status: 304,
        description: `If-None-Match matched the current ETag exactly; no body.`,
        schema: z.void(),
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `No catalog is available (construction failed at boot).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/providers/default-model",
    alias: "getDefaultModel",
    description: `Returns agents.defaults.default_model as a (provider, model) pair with the resolved context window and its source (ADR-066&#x27;s ResolveWindow(provider, model), absent until it lands). Registered as its own route with adminWrap (withAuth → RequireNotBypass): 401 unauthenticated, 503 under dev-mode bypass. DISPATCH ORDER: &quot;default-model&quot; is a reserved path segment — this route MUST be matched before the /providers/{id} handler, and &quot;default-model&quot; is never a valid provider id.
`,
    requestFormat: "json",
    response: DefaultModel,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `No default model is set (fresh install before onboarding&#x27;s explicit pick): &#x60;{&quot;error&quot;:&quot;no default model&quot;}&#x60;.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `dev_mode_bypass is active (RequireNotBypass guard).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/providers/default-model",
    alias: "updateDefaultModel",
    description: `Validates that the provider is configured and connected or signed_in (400 &#x60;{&quot;error&quot;:&quot;provider not configured&quot;,&quot;field&quot;:&quot;provider&quot;}&#x60;) and that the model is in the served catalog for that provider (400 &#x60;{&quot;error&quot;:&quot;model not in catalog for provider&quot;,&quot;field&quot;:&quot;model&quot;}&#x60;) — except rows with custom: true or locality: local, where any non-empty model is accepted with no live call. Persists agents.defaults.default_model under the config lock, emits audit provider.default_model.changed, triggers a reload and waits for it (500 &#x60;default model saved but config reload failed: &lt;reason&gt;&#x60; when it does not confirm); takes effect on the next turn. A ProviderUpdateRequest body sent here is a 400 on shape, never a PUT of a provider named &quot;default-model&quot;. adminWrap: 401 / 503 under bypass.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: DefaultModelUpdateRequest,
      },
    ],
    response: DefaultModel,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `dev_mode_bypass is active (RequireNotBypass guard).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/providers/image-model",
    alias: "getImageModel",
    description: `Returns agents.defaults.image_creation_model as a (provider, model) pair with its state, worked out from stored facts without asking the provider. Registered as its own route with adminWrap (withAuth → RequireNotBypass): 401 unauthenticated, 503 under dev-mode bypass. DISPATCH ORDER: &quot;image-model&quot; is a reserved path segment — this route MUST be matched before the /providers/{id} handler, and &quot;image-model&quot; is never a valid provider id.
`,
    requestFormat: "json",
    response: ImageModel,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `No image model is chosen: &#x60;{&quot;error&quot;:&quot;no image model&quot;}&#x60;.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `dev_mode_bypass is active (RequireNotBypass guard).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/providers/image-model",
    alias: "updateImageModel",
    description: `Checks the pair from stored facts only, without asking the provider, and only when it differs from the stored one. Refusals are 400 with &#x60;field&#x60;: provider — &quot;provider is required&quot;, &quot;provider not configured&quot;, &quot;provider cannot make pictures&quot;, &quot;provider not connected&quot;, &quot;provider uses its own address&quot;; model — &quot;model is required&quot;, &quot;model must be at most 256 characters&quot;. The model id is not checked against a list. PUT /config and the set_config tool use the same check and texts. Persists agents.defaults.image_creation_model under the config lock and emits audit provider.image_model.changed. The save puts it in use, without a reload, from the next picture on. A 500 with code saved_not_refreshed means that the change was saved but is not in use yet (details.keys names the changed keys). Any other 500 means that nothing was changed. adminWrap: 401 / 503 under bypass.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: ImageModelUpdateRequest,
      },
    ],
    response: ImageModel,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `dev_mode_bypass is active (RequireNotBypass guard).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "delete",
    path: "/providers/image-model",
    alias: "deleteImageModel",
    description: `Clears agents.defaults.image_creation_model, also when its provider is signed out. Agents then can&#x27;t make pictures. Emits audit provider.image_model.changed. A 500 with code saved_not_refreshed means that it was removed from the file but is still in use (details.keys names the changed keys). Any other 500 means that nothing was changed. When none is chosen, it answers 204 and changes nothing. adminWrap: 401 / 503 under bypass.
`,
    requestFormat: "json",
    response: z.void(),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `dev_mode_bypass is active (RequireNotBypass guard).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/providers/image-models",
    alias: "listImageModels",
    description: `Returns the image models of every provider that is connected, uses its original address and can make pictures. OpenRouter&#x27;s list is loaded live; the others are fixed. A live list that fails is list_failed in its group, not an error, and does not affect the other groups. adminWrap: 401 / 503 under bypass, both before any provider is asked. DISPATCH ORDER: &quot;image-models&quot; is a reserved path segment, matched before the /providers/{id} handler and never a valid provider id.
`,
    requestFormat: "json",
    response: ImageModelList,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `dev_mode_bypass is active (RequireNotBypass guard).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/rooms/:id",
    alias: "getRoom",
    description: `Spec K23. Landing 1 of the Omnipus system agent spec (omnipus-system-agent-spec.md); handler arrives with WU-15.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: Room,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "delete",
    path: "/rooms/:id",
    alias: "deleteRoom",
    description: `Spec K24 (FR-207). Landing 1 of the Omnipus system agent spec (omnipus-system-agent-spec.md); handler arrives with WU-15. The team room is not deletable (422).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: z.void(),
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 422,
        description: `Validation failed — semantically invalid input.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "patch",
    path: "/rooms/:id/members",
    alias: "updateRoomMembers",
    description: `Spec K24 (FR-204, FR-207). Landing 1 of the Omnipus system agent spec (omnipus-system-agent-spec.md); handler arrives with WU-15. The team room accepts only mute and unmute (other actions 422).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: RoomMembersUpdateRequest,
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: Room,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 422,
        description: `Validation failed — semantically invalid input.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/rooms/:id/messages",
    alias: "getRoomHistory",
    description: `#1332. Read the complete retained transcript, including entries older than the newest 10,000 returned by attach. With before_seq omitted, select the newest page including the newest entry. Otherwise select only entries with seq strictly less than before_seq. Return the newest limit eligible entries in strictly ascending seq order. A cursor need not equal an entry sequence; gaps do not prove that older entries exist.
The newest entry sequence is the greatest actual entry seq in the room at the locked read, or 0 for an empty room, not the room stream&#x27;s high-water sequence. A cursor greater than that entry sequence is a 400, never clamped. Select entries, continuation and delivery projections from the same room-locked view. Paging does not change entries, membership, the live stream cursor or the forward attach subscription.
Uses exactly the existing authenticated room-read access and room-open path. Authenticate first, validate limit, validate before_seq syntax, open the room, then check the cursor&#x27;s room-dependent upper bound. Query rules apply with inbound validation enabled or disabled. Missing, invalid or deleted rooms and missing workspaces return the existing 404 ErrorResponse with error &quot;no such group chat&quot;. Paused, read-only and hidden-but-not-deleted rooms remain readable while the room and workspace exist. Storage/recovery failures remain errors, normally 500, never successful empty pages. No new reader-membership model or 403.
Invalid, empty, duplicated, overflowing or out-of-range limit returns exactly 400 {&quot;error&quot;:&quot;limit must be an integer from 1 to 1000&quot;}. Invalid, empty, duplicated, overflowing or non-positive before_seq returns exactly 400 {&quot;error&quot;:&quot;before_seq must be a positive int64 integer&quot;}. A valid positive cursor beyond the newest entry sequence returns exactly 400 {&quot;error&quot;:&quot;before_seq must not be greater than the newest entry seq&quot;}. These use the existing ErrorResponse with no additional error fields.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "before_seq",
        type: "Query",
        schema: z.number().int().gte(1).optional(),
      },
      {
        name: "limit",
        type: "Query",
        schema: z.number().int().gte(1).lte(1000).optional().default(100),
      },
    ],
    response: RoomHistoryResponse,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/rooms/:id/messages",
    alias: "postRoomMessage",
    description: `Spec K26 (FR-166). Landing 1 of the Omnipus system agent spec (omnipus-system-agent-spec.md); handler arrives with WU-15. Accepted for recording; the recorded entry arrives over the WebSocket as room_entry with the same client_message_id.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: RoomMessageRequest,
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: z.void(),
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 422,
        description: `Validation failed — semantically invalid input.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/schedules",
    alias: "listSchedules",
    description: `Returns all schedules visible to the authenticated user (#264).`,
    requestFormat: "json",
    response: ScheduleList,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/schedules",
    alias: "createSchedule",
    description: `Creates a schedule owned by the given agent. The owner must be an agent the caller is permitted to use (403 otherwise).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: ScheduleCreate,
      },
    ],
    response: Schedule,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/schedules/:id",
    alias: "getSchedule",
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: Schedule,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/schedules/:id",
    alias: "updateSchedule",
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: ScheduleUpdate,
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: Schedule,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "delete",
    path: "/schedules/:id",
    alias: "deleteSchedule",
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: z.void(),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/schedules/:id/pause",
    alias: "pauseSchedule",
    description: `Flips enabled (pause/resume) and returns the updated schedule (#264).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: Schedule,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/schedules/:id/run",
    alias: "runSchedule",
    description: `Fires the schedule immediately, respecting the overlap guard and concurrency cap (#264).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: ScheduleRunResult,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/secret-requests/:id",
    alias: "getSecretRequest",
    description: `Spec K5 (FR-079). Landing 1 of the Omnipus system agent spec (omnipus-system-agent-spec.md); handler arrives with WU-4. Value-free: returns the state and, when submitted, the reference names. A request that is unknown or not accessible to the caller&#x27;s account is 404.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: SecretRequestState,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Saved request state is unavailable (the service is not ready, or saved state could not be read or reconciled). This is not absence and not success; retrying this read is safe.
`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/secret-requests/:id/submit",
    alias: "submitSecretRequest",
    description: `Spec K5, §6.2, §6.7 (FR-062, FR-063). Landing 1 of the Omnipus system agent spec (omnipus-system-agent-spec.md); handler arrives with WU-4. Authenticated web user only. Body is exactly one of &#x60;values&#x60; or &#x60;cancel: true&#x60;. All trust and payload checks run before the atomic store publication; a refusal or failed save writes no values. After publication, a metadata or continuation-dispatch failure returns 503 with state submitted and the committed references. The submission IS saved; boot or chat attach retries an undelivered continuation. If the request service or its saved state is unavailable before this attempt reaches publication, 503 instead carries an ErrorResponse: this attempt stored no values and returns no authoritative state. It does not prove that no request or earlier submission exists; read the state, or retry the same request id once available, and never resend values automatically. A repeated submit is idempotent and returns 409 with the same committed state, without storing another version. Malformed bodies (both values and cancel, missing or extra field, null, value outside limits, NUL) are 400 with a value-free message; a body over 65,536 bytes is 413; a request not pending is 409 with its current state. A card of kind website_step (spec browser-agent-parity FR-052) stores nothing and starts no turn. It is answered after the attempt to put the value into the page: 200 &#x60;submitted&#x60; when it is there, 409 &#x60;refused&#x60; when it is not.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: z.union([z.unknown(), z.unknown()]),
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: SecretRequestState,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `The stored request&#x27;s recipient kind is &#x60;program&#x60; and the caller is not a signed-in person&#x27;s browser session (&quot;this action requires a signed-in person&quot;). Decided before the body is read (spec cli-credentials FR-028).
`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `The request is not pending (including a duplicate submit); body is its current state.`,
        schema: SecretRequestState,
      },
      {
        status: 413,
        description: `Body larger than 65,536 bytes.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `The save failed before publication. No submitted values were stored; the request remains pending. The error is value-free.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `One of two bodies. A SecretRequestState body means the submission IS committed, but post-commit metadata or continuation dispatch is not confirmed: it has state submitted and the committed reference_names. Boot or chat attach retries an undelivered continuation; re-submitting returns 409 with the same state and never stores another version. An ErrorResponse body means the service or saved request state was unavailable before this attempt reached publication: this attempt committed no values and no authoritative state is returned. A pending or earlier submitted request may still exist; retry the same request id once available and never resend values automatically.
`,
        schema: z.union([SecretRequestState, ErrorResponse]),
      },
    ],
  },
  {
    method: "get",
    path: "/secrets",
    alias: "listSecrets",
    description: `Spec K6 (FR-073, FR-086, FR-241). Landing 1 of the Omnipus system agent spec (omnipus-system-agent-spec.md); handler arrives with WU-6. Names and metadata only, never a value. Website logins (kind &#x60;website_login&#x60;) carry their owner and user name; the task screens offer those of the task&#x27;s agent and workspace whose state is &#x60;selected&#x60; (spec browser-agent-parity FR-051).
`,
    requestFormat: "json",
    response: z.array(SecretNameEntry),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Service unavailable — e.g. credential store locked.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "patch",
    path: "/secrets/:reference/options",
    alias: "updateSecretOptions",
    description: `Spec K49 (FR-241). Landing 1 of the Omnipus system agent spec (omnipus-system-agent-spec.md); handler arrives with WU-5. Private kind only (another kind is 422); authenticated web user only; audited.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: z.object({ available_in_channel_turns: z.boolean() }),
      },
      {
        name: "reference",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: SecretNameEntry,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 422,
        description: `Validation failed — semantically invalid input.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Service unavailable — e.g. credential store locked.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/security/audit-log",
    alias: "getAuditLogToggle",
    description: `Returns whether audit logging is currently enabled. Note: this is distinct from GET /api/v1/audit-log which returns entries. This endpoint controls the audit_log config flag.
`,
    requestFormat: "json",
    response: z.object({ enabled: z.boolean() }),
    errors: [
      {
        status: 401,
        description: `Missing or invalid bearer token.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/security/audit-log",
    alias: "updateAuditLogToggle",
    description: `Persists sandbox.audit_log to config.json. Requires restart — the response includes applied_enabled which reflects the value before this save (currently running state). Changes are audit-logged before disabling.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: z.object({ enabled: z.boolean() }),
      },
    ],
    response: AuditLogUpdateResponse,
    errors: [
      {
        status: 400,
        description: `Missing or invalid enabled field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `dev_mode_bypass is active (RequireNotBypass guard).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/security/exec-proxy-status",
    alias: "getExecProxyStatus",
    description: `Returns whether the exec proxy is configured and currently bound. Operators use this to distinguish &quot;disabled by config&quot; from &quot;failed to bind&quot; from &quot;running normally&quot;.
`,
    requestFormat: "json",
    response: ExecProxyStatus,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/security/permissions",
    alias: "getPermissionSettings",
    description: `Skills &amp; Tools spec C-2. Returns the complete stored maps: tool permissions, skill permissions, tool levels, skill levels and skill trust. It replaces the retired GET routes for tool policies and skill trust (C-22 row 6).
`,
    requestFormat: "json",
    response: PermissionSettings,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "patch",
    path: "/security/permissions",
    alias: "patchPermissionSettings",
    description: `Skills &amp; Tools spec C-2. Changes only the keys the request names, under the config write lock: read stored config, change the named keys, write atomically, reload agents. A key the request does not name is never written. The whole request is validated before anything is written; one bad key → 400 naming the first bad key, nothing saved. A request whose values equal the stored values is valid: 200, nothing written, no audit entry, running agents reloaded again (this is how &quot;Retry applying&quot; works, C-16). One audit entry per changed key. A changed tool or skill permission ends that tool&#x27;s or skill&#x27;s running timed allowances for every agent (C-26 point 7).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: PermissionSettingsPatch,
      },
    ],
    response: PermissionSettings,
    errors: [
      {
        status: 400,
        description: `Nothing stored. Texts include &quot;Nothing to change.&quot; (no key named), a null member or value (naming the key), &quot;&#x60;&lt;key&gt;&#x60; is not a known skill.&quot;, &quot;&#x60;&lt;key&gt;&#x60; is listed twice.&quot;, &quot;Use allow, ask or deny.&quot; (skill_trust), &quot;&#x60;&lt;tool&gt;&#x60; has no permission of its own.&quot; (ToolSearch, Skill), a locked level, allow for an always-ask tool, and today&#x27;s tool-key validation errors.
`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Conflict — e.g. resource already exists.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Nothing was stored (the atomic write did not happen): &quot;Not saved: the settings file could not be written.&quot;
`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Stored, not applied to running agents. The error field is exactly &quot;The settings were saved, but could not be applied to running agents. Retry applying the change, or restart Omnipus.&quot;
`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/security/prompt-guard",
    alias: "getPromptGuard",
    description: `Returns the current prompt injection detection strictness level. Default is &quot;medium&quot;. Requires restart is always false (hot-reloaded).
`,
    requestFormat: "json",
    response: PromptGuardResponse,
    errors: [
      {
        status: 401,
        description: `Missing or invalid bearer token.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/security/prompt-guard",
    alias: "updatePromptGuard",
    description: `Persists the new prompt injection level. The save puts it in use, without a reload or restart; requires_restart is true only when that failed after the level was saved.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: PromptGuardUpdateRequest,
      },
    ],
    response: PromptGuardUpdateResponse,
    errors: [
      {
        status: 400,
        description: `Invalid level value.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `dev_mode_bypass is active (RequireNotBypass guard).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/security/rate-limits",
    alias: "getRateLimits",
    description: `Returns the current per-agent sliding-window rate-limit config: the two caps max_agent_llm_calls_per_hour and max_agent_tool_calls_per_minute (0 &#x3D; unlimited), and enabled, true when either cap is above 0. Per ADR-053 D12 the SEC-26 USD daily cost cap was retired; no cost is returned. Hot-reloaded — requires_restart is always false on PUT.
`,
    requestFormat: "json",
    response: RateLimitsResponse,
    errors: [
      {
        status: 401,
        description: `Missing or invalid bearer token.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/security/rate-limits",
    alias: "updateRateLimits",
    description: `Partial update — any subset of the two per-agent cap fields (max_agent_llm_calls_per_hour, max_agent_tool_calls_per_minute). The retired daily_cost_cap_usd field (ADR-053 D12) is rejected with HTTP 400. Strict type validation rejects JSON strings in numeric fields, floats in integer fields, negative values, NaN/Inf, and overflow. Changes are hot-reloaded (requires_restart: false).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: RateLimitsUpdateRequest,
      },
    ],
    response: RateLimitsUpdateResponse,
    errors: [
      {
        status: 400,
        description: `Invalid field types or values.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `dev_mode_bypass is active (RequireNotBypass guard).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/security/retention/sweep",
    alias: "triggerRetentionSweep",
    description: `Immediately purges session directories older than the configured retention window. Returns 409 if a sweep is already in progress. Returns skipped_reason&#x3D;&quot;disabled&quot; when retention is disabled. Emits audit with resource&#x3D;&quot;storage.retention.sweep&quot;.
`,
    requestFormat: "json",
    response: RetentionSweepResult,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Sweep already in progress.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `dev_mode_bypass is active (RequireNotBypass guard).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/security/sandbox-config",
    alias: "getSandboxConfig",
    description: `Returns the full sandbox configuration including mode, network settings, SSRF controls, and agent defaults.
`,
    requestFormat: "json",
    response: SandboxConfig,
    errors: [
      {
        status: 401,
        description: `Missing or invalid bearer token.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Agent loop not initialized.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/security/sandbox-config",
    alias: "updateSandboxConfig",
    description: `Partial update — any subset of mode, allow_network_outbound, allowed_paths, ssrf_enabled, ssrf_allow_internal, ssrf.allow_internal, auto_approve. At least one field required. mode and allowed_paths are restart-gated (requires_restart&#x3D;true). SSRF and auto_approve are hot-reloaded. A 500 with code saved_not_refreshed means the change was saved but is not in use yet (details.keys names the changed keys). Protected by RequireNotBypass middleware (returns 503 when dev_mode_bypass is active).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: SandboxConfigUpdate,
      },
    ],
    response: SandboxConfig,
    errors: [
      {
        status: 400,
        description: `Validation error (invalid mode, profile, or path).`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `dev_mode_bypass is active (RequireNotBypass guard).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/security/sandbox-status",
    alias: "getSandboxStatus",
    description: `Returns the active sandbox backend, kernel capabilities, enforcement flags, and bind-port-rule count. Lets operators distinguish enforce from permissive from off states.
`,
    requestFormat: "json",
    response: SandboxStatus,
    errors: [
      {
        status: 401,
        description: `Missing or invalid bearer token.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Agent loop not initialized.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/security/session-scope",
    alias: "getSessionScope",
    description: `Returns the dm_scope configuration value. Controls how incoming direct messages from channels are routed to session threads. Defaults to &quot;per-channel-peer&quot; when not explicitly configured.
`,
    requestFormat: "json",
    response: SessionScopeResponse,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/security/session-scope",
    alias: "updateSessionScope",
    description: `Persists the new dm_scope to config.json. Session routing is cached at boot so all changes require a gateway restart. The response always includes requires_restart&#x3D;true. Emits a security audit log entry.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: SessionScopeRequest,
      },
    ],
    response: SessionScopeUpdateResponse,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/sessions",
    alias: "listSessions",
    description: `Returns root sessions (parent_session_id &#x3D;&#x3D; &quot;&quot;) visible to the authenticated user, paged, each carrying a child_count (ADR-057 US-19/FR-091). Subordinate (&quot;delegate&quot;) sessions are reached a page at a time via the parent_session_id filter, or all at once (roots and subordinates together) via flat&#x3D;true (FR-104). Supports optional filtering by agent_id and type. When an agent store fails to enumerate sessions, or a session lifecycle journal unexpectedly fails to load, the page still returns its available rows plus distinguishable sanitized partial_errors and a valid next_cursor (FR-098; NAV-WAVE1 SF-2). An unreadable journal keeps its row with lifecycle_state, stop_note, and execution omitted, never null. A missing lifecycle record is normal and adds no token. Verifier-role sessions (type &quot;verifier&quot;, ADR-052 FR-036) are excluded by default regardless of the type filter unless include_verifier&#x3D;true is passed, and are never counted in child_count unless it is passed.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "agent_id",
        type: "Query",
        schema: z.string().optional(),
      },
      {
        name: "type",
        type: "Query",
        schema: z
          .enum([
            "chat",
            "task",
            "channel",
            "scheduled",
            "main",
            "verifier",
            "delegate",
          ])
          .optional(),
      },
      {
        name: "include_verifier",
        type: "Query",
        schema: z.boolean().optional().default(false),
      },
      {
        name: "parent_session_id",
        type: "Query",
        schema: z.string().optional(),
      },
      {
        name: "flat",
        type: "Query",
        schema: z.boolean().optional().default(false),
      },
      {
        name: "limit",
        type: "Query",
        schema: z.number().int().gte(1).optional(),
      },
      {
        name: "offset",
        type: "Query",
        schema: z.number().int().gte(0).optional(),
      },
    ],
    response: SessionPage,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/sessions",
    alias: "createSession",
    description: `Creates a new session for the specified agent. Returns HTTP 201 on success. The agent must exist (400 if not found).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: SessionCreateRequest,
      },
    ],
    response: Session,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/sessions/:id",
    alias: "getSession",
    description: `Returns authorized session metadata and required history_state. When history is available, messages and canonical page_info/continuation describe the bounded latest page (limit 40, min_rows 20), never the complete lifetime. This endpoint accepts no paging selectors. When history is unavailable after the bounded known-prefix recovery attempt, return metadata-only SessionDetail with history_state.status&#x3D;unavailable, omitting messages, page_info and every continuation field. This is not successful empty history or a missing session; routing and authorized live attach remain usable. Authentication, session-ID syntax and addressed-session eligibility/existence precede history access. No lifetime rebuild, preparation state or 503 path. Session detail, rename (PUT) and delete (DELETE) apply only to the bare /sessions/{id} address, with no sub-path. Unknown sub-paths return 404, never session detail. Known sub-paths are messages and tool-results, including their descendants; non-GET methods (OPTIONS preflight aside) return 405 with Allow: GET without renaming or deleting the session. GET messages/{history_position} is getSessionHistoryEntry, which validates the position itself.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: SessionDetail,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/sessions/:id",
    alias: "renameSession",
    description: `Updates the session title. Returns the updated session metadata. Rename applies only to PUT /sessions/{id}, with no sub-path. PUT on a known sub-path (messages or tool-results, including descendants) returns 405 with Allow: GET; an unknown sub-path returns 404. Neither refusal renames or deletes the session.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: z.object({ title: z.string().min(1).max(256) }),
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: Session,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "delete",
    path: "/sessions/:id",
    alias: "deleteSession",
    description: `Permanently removes the session directory including transcript and context. Returns {&quot;success&quot;: true} on success. Delete applies only to DELETE /sessions/{id}, with no sub-path. DELETE on a known sub-path (messages or tool-results, including descendants) returns 405 with Allow: GET; an unknown sub-path returns 404. Neither refusal renames or deletes the session.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: z.object({
      success: z.boolean(),
      reached: z.array(z.string()).optional(),
      unreachable: z
        .array(z.object({ id: z.string().min(1), reason: z.string() }))
        .optional(),
      skipped_newer_generation: z.array(z.string()).optional(),
      skipped_terminal: z.array(z.string()).optional(),
      partial: z.boolean().optional(),
    }),
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/sessions/:id/messages",
    alias: "getSessionMessages",
    description: `Returns SessionHistoryResponse, not a bare array. Select nearest whole source groups and emit ascending acceptance order. With no selectors, read the latest segment since the newest exact /clear marker. before/after are exclusive same-session history positions, not message IDs or live sequence cursors. Older reads stop at the first clear marker; before that marker explicitly crosses into one preceding segment without changing model context. Paired window_start/window_end delimit a closed already-displayed interval for window_refresh; optional before continues backward inside it, never from the current live tail. No message-neighborhood or ID-based lookup is provided. Authenticate, validate session-ID syntax and resolve addressed-session eligibility/existence/access first; then validate limit, min_rows, selector syntax/combinations; then resolve positions/range in that same session; then read the index/page. Unknown/foreign well-formed positions return 404 before range order checks. Known expired positions remain valid order boundaries. Parse raw query encoding and multiplicity: malformed percent escapes, repeated values, blanks and null-like values are errors, never silently dropped or trimmed. Numeric inputs are one digits-only decimal integer (leading zeroes permitted), never clamped; signs, whitespace, fractions, exponents and overflow reject. Unknown keys enable no additional mode. has_earlier/has_later and next_before/next_after reflect actual eligible retained lookahead in the read domain (only the closed interval for window_refresh). Cursors exist iff the respective flag is true and equal the first/last selected position. Empty and exactly-full terminal pages have no phantom continuation. Page metadata replaces X-Has-Earlier-Messages as the paging authority. The shared projector meters the larger prepared REST/history-WS encoding under a server-owned 4194304-byte soft budget; whole groups and advisory min_rows take precedence. At least one whole eligible group remains. True end, clear, range or 100-source-group cap can underfill; the soft budget alone cannot underfill the floor. An individual group&#x27;s drawn weight may exceed the row target or 100. A hard 8388608-byte page selection ceiling (page_info.byte_ceiling, stop_reason byte_ceiling) may stop below min_rows; the first group is always whole. Tool results over 51,200 encoded bytes are shown as a HistoryResultPreview and ordinary message text over 65,536 UTF-8 bytes as a preview with content_original_size_bytes; getSessionHistoryEntry returns the full occurrence (chat-history paging spec, &quot;Amendment 2026-10-27 (founder, #1452 D2)&quot;). No lifetime read/rebuild, 503/preparing state or full-history fallback. This sub-path accepts GET only. Other methods (OPTIONS preflight aside) return 405 with Allow: GET without renaming or deleting the session; those operations require the bare /sessions/{id} address. Nested messages/... paths are the getSessionHistoryEntry address: GET there validates the position, and other methods (OPTIONS preflight aside) return 405 with Allow: GET.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "limit",
        type: "Query",
        schema: z.number().int().gte(20).lte(100).optional().default(40),
      },
      {
        name: "min_rows",
        type: "Query",
        schema: z.number().int().gte(1).lte(100).optional().default(20),
      },
      {
        name: "before",
        type: "Query",
        schema: z
          .string()
          .min(47)
          .max(47)
          .regex(/^hp1_[A-Za-z0-9_-]{43}$/)
          .optional(),
      },
      {
        name: "after",
        type: "Query",
        schema: z
          .string()
          .min(47)
          .max(47)
          .regex(/^hp1_[A-Za-z0-9_-]{43}$/)
          .optional(),
      },
      {
        name: "window_start",
        type: "Query",
        schema: z
          .string()
          .min(47)
          .max(47)
          .regex(/^hp1_[A-Za-z0-9_-]{43}$/)
          .optional(),
      },
      {
        name: "window_end",
        type: "Query",
        schema: z
          .string()
          .min(47)
          .max(47)
          .regex(/^hp1_[A-Za-z0-9_-]{43}$/)
          .optional(),
      },
    ],
    response: SessionHistoryResponse,
    errors: [
      {
        status: 400,
        description: `Invalid paging input after session access. ErrorResponse.error is exactly &quot;limit must be an integer from 20 to 100&quot;, &quot;min_rows must be an integer from 1 to limit&quot;, &quot;invalid history position&quot; (malformed, duplicate, blank, badly encoded, wrong-version or non-47-character selector), or &quot;invalid history page range&quot; (before+after, unpaired/reversed endpoints, after with a range, or before outside it). Unknown/foreign well-formed positions resolve to 404 before range order checks. No latest-page substitution.
`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Existing access/missing-session refusal &quot;session not found&quot; precedes paging. Otherwise an unknown/foreign well-formed position gives exactly &quot;history position not found&quot;; no foreign lookup, parent fallback or reset.
`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `This sub-path accepts GET only. Any other method returns 405 with response header Allow: GET, except OPTIONS, the browser preflight request, which the gateway answers before the sessions handler runs. The session is not renamed or deleted.
`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Required index unavailable after the bounded reconciliation check: ErrorResponse.error is exactly &quot;This conversation&#x27;s history could not be loaded.&quot; A valid known prefix with at most 64 combined pending archive/disposition/confirmed rolled-expiry mutations can reconcile once; a missing/incompatible baseline, inconsistency or 65+ gap cannot seed a partial index or batch-walk history. Other required storage/projection failures retain the fixed redacted session-storage error. Prior view and authorized live controls remain usable; no success/empty partial history, 503 or preparing progress.
`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/sessions/:id/messages/:history_position",
    alias: "getSessionHistoryEntry",
    description: `Returns the full public projection of exactly one saved history occurrence, addressed by the same opaque same-session history_position a history page carries (chat-history paging spec, &quot;Amendment 2026-10-27 (founder, #1452 D2)&quot;, A2.1/A2.2). It is the same reduction as the page reader after tool-call effects, cancellation and disposition, with display shortening off, at the server&#x27;s current read cut: the response never carries a HistoryResultPreview marker and never carries content_original_size_bytes. It never returns the private archive envelope or a pre-correction value, and the read writes nothing (archive, positions, index, tool_results/ and model context are unchanged). It is a position-addressed read, not a UI navigation destination, an around selector or a message-ID resolver. Authorization is identical to getSessionMessages and is applied in the same order before any position work: the registered auth wrapper (valid cookie, configured user bearer or CLI bearer; invalid or revoked credentials refused), session-ID syntax, main-session eligibility, then session existence/metadata. No new per-user ownership rule is introduced. Refusal checks run in this precedence order: 401, 400 invalid session ID, 404 &quot;session not found&quot;, 400 &quot;invalid history position&quot;, 404 &quot;history position not found&quot;, 410 &quot;history entry expired&quot;. This order does not override the storage-primary rule shared with getSessionMessages: a cleanup storage failure combined with cancellation, an unknown position or any selector error is the sanitized storage 500, never 404 or 410. This sub-path accepts GET only. Other methods (OPTIONS preflight aside) return 405 with Allow: GET without renaming or deleting the session; those operations require the bare /sessions/{id} address.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "history_position",
        type: "Path",
        schema: z
          .string()
          .min(47)
          .max(47)
          .regex(/^hp1_[A-Za-z0-9_-]{43}$/),
      },
    ],
    response: Message,
    errors: [
      {
        status: 400,
        description: `ErrorResponse.error is exactly &quot;invalid session ID&quot; for a malformed session ID (checked before any session lookup), or exactly &quot;invalid history position&quot; for a malformed, blank, badly encoded, wrong-version or non-47-character position (checked only after the session refusals below).
`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `ErrorResponse.error is exactly &quot;session not found&quot; for a missing session store, session metadata that does not exist, or a main session the caller is not eligible to read, checked before any position work (also when the position is malformed). Otherwise exactly &quot;history position not found&quot; for an unknown or foreign well-formed position; there is no foreign lookup, and a foreign session&#x27;s expired position is also unknown here.
`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `This sub-path accepts GET only. Any other method returns 405 with response header Allow: GET, except OPTIONS, the browser preflight request, which the gateway answers before the sessions handler runs. The session is not renamed or deleted.
`,
        schema: ErrorResponse,
      },
      {
        status: 410,
        description: `ErrorResponse.error is exactly &quot;history entry expired&quot;: a same-session position proven expired by its retention tombstone, including a sweep during the read. No content and no other metadata. A corrupt or missing index is never reported as expiry; it is the 500 below.
`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `The existing sanitized errors, all recoverable by retry: session metadata that exists but cannot be read (corruption, permission or I/O) and an unreadable workspace record during the main-session eligibility check use the fixed redacted session-storage error; a required index that is unavailable after the bounded reconciliation check uses exactly &quot;Session history is unavailable. Retry after the operator restores its index.&quot;; other required storage/projection failures, including a cleanup storage failure combined with cancellation, an unknown position or a selector error, use the fixed redacted session-storage error.
`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/sessions/:session_id/previews/:tool_call_id/retry",
    alias: "retrySessionPreview",
    description: `Re-renders the page thumbnails of one earlier preview_document call (office-preview spec §5.2, §5.3; FQ2 r2 A) when its thumbnail outcome was unavailable or partial. Same limits and admission as the tool; authorization is the requesting person&#x27;s access to the session and to the preview&#x27;s source as a file of the session workspace&#x27;s Library (work folder and mounts, under the Library&#x27;s own protected-file rules); a source outside that Library cannot be retried. The source must be unchanged: its current SHA-256 (first 12 hex) must equal the recorded MediaPreview.source_version. Returns 202 once the retry is admitted and started; the result arrives asynchronously as a new MediaFrame (presentation &quot;page_thumbnails&quot;) with the same tool_call_id, never in this response. No request body.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "session_id",
        type: "Path",
        schema: z.string().min(1).max(255),
      },
      {
        name: "tool_call_id",
        type: "Path",
        schema: z.string().min(1).max(255),
      },
    ],
    response: PreviewRetryResponse,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `The preview&#x27;s source is not a file of the session workspace&#x27;s Library, or the Library refuses it. ErrorResponse.code is exactly &#x60;preview_source_not_in_library&#x60;; the source path is never echoed.
`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Unknown session, no access to the session (indistinguishable, as on every session route), or no preview_document call with this id in the session.
`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `The source file changed since the preview: ErrorResponse.code is exactly &quot;preview_source_changed&quot; (current digest differs from source_version). Or the requested tool_call_id is carried by more than one record in the chat (#1610): ErrorResponse.code is exactly &quot;preview_call_id_not_unique&quot; — the retry cannot resolve one occurrence, and it is refused before any source is read.
`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `The PDF renderer is not installed, damaged or disabled: ErrorResponse.code is exactly &quot;preview_renderer_unavailable&quot;.
`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/sessions/:session_id/tool-results/:ref",
    alias: "getToolResult",
    description: `Returns the full JSON body of a tool result that was emitted as a ToolResultRef sentinel on the WebSocket. The result is scoped to the session that produced it — a ref from session A cannot be fetched under session B&#x27;s path. The SPA fetches this lazily when the user expands a clamped tool call, keeping main-thread memory bounded during high-volume agent activity. This sub-path accepts GET only. Other methods (OPTIONS preflight aside) return 405 with Allow: GET without renaming or deleting the session; those operations require the bare /sessions/{id} address. The tool-results prefix and its descendants are known sub-paths; the read handler still validates the path and ref and answers 400 for a malformed one (for example a missing ref), so a known prefix alone does not guarantee a successful GET.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "session_id",
        type: "Path",
        schema: z.string().min(1).max(255),
      },
      {
        name: "ref",
        type: "Path",
        schema: z.string().min(1).max(64),
      },
    ],
    response: z.unknown(),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `This sub-path accepts GET only. Any other method returns 405 with response header Allow: GET, except OPTIONS, the browser preflight request, which the gateway answers before the sessions handler runs. The session is not renamed or deleted.
`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "delete",
    path: "/sessions/all",
    alias: "clearAllSessions",
    description: `Deletes every ordinary chat. Main chats are never deleted (a main chat is deleted only together with its agent), and neither are the helper sessions that belong to a main chat. Each chat is stopped before it is deleted; a chat that will not stop, or whose data cannot be read or removed, is kept. Returns the count of deleted chats and fixed-text warnings that count the chats that were kept and the main chats that were left alone.
`,
    requestFormat: "json",
    response: ClearAllSessionsResponse,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/settings/context",
    alias: "getContextSettings",
    description: `Returns the per-surface tool-result caps, tool_result_share_fraction (finite fraction of the resolved model window W, 0 &lt; f ≤ 1, default 0.5), the ingest bound, the global default context window and the per-(provider, model) window overrides. User-facing location: Settings → Limits; Tool-result share limit displays a percentage. Readable by any authenticated user (withAuth, the /settings/memory precedent — not RequireNotBypass).
`,
    requestFormat: "json",
    response: ContextSettings,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/settings/context",
    alias: "updateContextSettings",
    description: `Partial update — an omitted field is unchanged; model_overrides, when present, replaces the whole list; default_context_window null clears it. 400 ErrorResponse naming the field and valid interval on: any cap &gt; 150,000 or &lt; 1; tool_result_share_fraction must be a finite JSON number with 0 &lt; f ≤ 1 (numeric 1 is allowed; null, strings, booleans, zero, negatives and values &gt; 1 are invalid); ingest_bound_bytes ≥ 8,388,608 or &lt; 1; model_overrides[].context_window &lt; 1. Malformed/nonfinite JSON and unknown fields are rejected with 400. The wire carries a fraction, not a percentage; 12.5% is 0.125. Every 200 write triggers a registry reload so the next turn uses the new values without a restart; overrides whose provider no longer exists are pruned on write. Writable by any authenticated user (withAuth). The sent fields are applied to the stored values read INSIDE the config write lock (Settings redesign #1519, FR-021): two writes changing different fields both survive in either order; on the same field the later write wins; a list value is one field. When config.json was written but the live refresh or reload failed afterwards, the answer is 500 ErrorResponse with code &quot;saved_not_refreshed&quot; and details.keys naming the changed context.&lt;field&gt; paths — saved, not in use — and the keys are recorded as apply_failed entries in GET /config/pending-restart inside the write lock, before the response is sent (#995, FR-102). A failure before config.json was written answers 500 without that code.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: ContextSettingsUpdate,
      },
    ],
    response: ContextSettings,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Failed before the write (no code), or written and then the live refresh/reload failed (code &quot;saved_not_refreshed&quot;, details.keys).
`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/settings/memory",
    alias: "getMemorySettings",
    description: `Returns the global memory/recap and retention settings (agents.defaults.* and storage.retention fields). Readable by any authenticated user. Never exposes secrets.
`,
    requestFormat: "json",
    response: MemorySettings,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/settings/memory",
    alias: "updateMemorySettings",
    description: `Writes the global memory/recap settings. Reads/writes ONLY the MemorySettings fields — no merge of sibling config sections or secrets (A2/G-02). Writable by any authenticated user (operator decision, no admin gate). Uses safeUpdateConfigJSON server-side to preserve all other config fields including API keys. Retention is NOT writable here: a body carrying session_days or memory_retros_days is refused with 400 naming the field, nothing in the body is applied — including its other fields — and this holds whatever gateway.validate_inbound is (Settings redesign #1519, FR-045). Retention is changed only through PUT /settings/retention.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: MemorySettings,
      },
    ],
    response: MemorySettings,
    errors: [
      {
        status: 400,
        description: `Invalid field value, or a retired retention field (session_days / memory_retros_days) in the body.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/settings/retention",
    alias: "getRetentionSettings",
    description: `Returns RetentionSettings: how long chat history and memory are kept, as stored. The read shape has no range so a hand-edited out-of-range value can be shown and repaired; 0 or a negative stored day count is returned as its effective default (90 / 180). keep_everything_forever mirrors the legacy config-file-only storage.retention.disabled. Writable by any authenticated user (withAuth + RequireNotBypass, the /settings/memory posture; no password).
`,
    requestFormat: "json",
    response: RetentionSettings,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `dev_mode_bypass is active (RequireNotBypass guard).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/settings/retention",
    alias: "updateRetentionSettings",
    description: `The only write path for retention (Settings redesign #1519, C-3). Takes RetentionSettingsUpdate, applies the sent fields to the stored values read inside the config write lock, writes once, and answers 200 with RetentionSettings. Ranges are enforced in the handler whatever gateway.validate_inbound is (review MAJ-004): session_days 1–365, memory_retros_days 1–730 (validated whenever sent, also while memory_retros_forever is true), memory_retros_forever a boolean; a body carrying keep_everything_forever or any unknown field, an empty body, and a wrong type each answer 400 naming the field and its range. Every other writer that would change the effective retention values — the generic PUT /config included — is refused by effect (FR-044). If config.json was written but the running settings could not be refreshed afterwards, the answer is 500 ErrorResponse with code &quot;saved_not_refreshed&quot; and details.keys naming the changed storage.retention.* keys, which are also listed as apply_failed in GET /config/pending-restart (C-6 outcome table): saved, not in use; the retention sweeps keep the running values until a later refresh or a restart. A failure before config.json was written answers 500 without that code.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: RetentionSettingsUpdate,
      },
    ],
    response: RetentionSettings,
    errors: [
      {
        status: 400,
        description: `A field outside its range or type, an unknown or read-only field, or an empty body.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Failed before the write (no code), or written and then the live refresh failed (code &quot;saved_not_refreshed&quot;, details.keys).
`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `dev_mode_bypass is active (RequireNotBypass guard).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/settings/third-party-agents",
    alias: "getThirdPartyAgentSettings",
    description: `Returns the saved program path and standard parameters for each external CLI (claude-code, codex, opencode); all three rows are always present (&quot;&quot; when nothing is saved), each with a live detection result that is never stored. Signed-in person only (RequirePersonSession): no session 401, an agent or tool token 403; no password step.
`,
    requestFormat: "json",
    response: ThirdPartyAgentSettingsView,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/settings/third-party-agents",
    alias: "updateThirdPartyAgentSettings",
    description: `Replaces the whole section in one call (a CLI key absent from &#x60;clis&#x60; is saved as {path: &quot;&quot;, preset_args: &quot;&quot;}). Every row is validated before anything is written, in the order claude-code, codex, opencode, path before preset_args; the first failing row and field is returned as 400 (code cli_path_invalid or cli_preset_invalid, field clis.&lt;cli&gt;.path or clis.&lt;cli&gt;.preset_args, details.cli, details.check; never the path, which goes to the server log only) and nothing is written, valid rows included. An unknown CLI key or field gets the request-schema 400. No revision and no 409: the last save wins. Signed-in person only (RequirePersonSession): no session 401, an agent or tool token 403; no password step. A 500 with code saved_not_refreshed means the write reached disk and the change is audited, but the running settings could not be refreshed; saving again applies it. That answer carries details.keys naming the changed clis.&lt;cli&gt; dotted keys, and the keys are recorded as apply_failed entries in GET /config/pending-restart inside the write lock, before the response is sent (Settings redesign #1519, FR-102).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: ThirdPartyAgentSettings,
      },
    ],
    response: ThirdPartyAgentSettingsView,
    errors: [
      {
        status: 400,
        description: `A row failed validation, or the body does not match the schema. Nothing was written.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/skills",
    alias: "listSkills",
    description: `Returns all skills installed in ~/.omnipus/skills/. Returns an empty array when no skills are installed.
`,
    requestFormat: "json",
    response: z.array(Skill),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "delete",
    path: "/skills/:name",
    alias: "deleteSkill",
    description: `Deletes an installed user-owned skill through the change pipeline (a delete_skill version is recorded; history is kept until retention). revision is the caller&#x27;s expected revision; a mismatch is 409 SKILL_CHANGED. Built-in skills are refused with 403.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "name",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "revision",
        type: "Query",
        schema: z.string().regex(/^[a-f0-9]{64}$/),
      },
    ],
    response: ConfigurationMutationState,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `The skill is a built-in skill and is read-only (BUILTIN_READ_ONLY).`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Conflict — e.g. resource already exists.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Storage failure, before publication or after publication (partial deletion).`,
        schema: ConfigurationMutationFailureState,
      },
    ],
  },
  {
    method: "put",
    path: "/skills/:name/category",
    alias: "setSkillCategory",
    description: `Skills &amp; Tools spec C-21. Allowed only while the stored category is uncategorised; after that no edit exists.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: SkillCategoryUpdateRequest,
      },
      {
        name: "name",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: Skill,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `The category is already set: &quot;The category is set at install and cannot be changed.&quot;
`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/skills/:name/copy",
    alias: "copySkill",
    description: `Creates a new user-owned skill from the named skill; the copy&#x27;s frontmatter name is rewritten to new_id. The copy starts ungranted.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: SkillCopyRequest,
      },
      {
        name: "name",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: Skill,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Conflict (SKILL_EXISTS, BUILTIN_NAME_RESERVED). A copy refused by the save check (SAVE_CHECK_FAILED) answers 400.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Storage failure, before publication or after publication (partial save).`,
        schema: ConfigurationMutationFailureState,
      },
    ],
  },
  {
    method: "post",
    path: "/skills/:name/trust-approval",
    alias: "approveSkillVersion",
    description: `Skills &amp; Tools spec C-24. More actions → &quot;Approve this version&quot;. A person&#x27;s action only: no agent tool reaches this endpoint. Stores a trust approval of the revision the screen showed, in the protected system area; audited as skill.trust_approved.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: SkillTrustApprovalRequest,
      },
      {
        name: "name",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: SkillTrustApproval,
    errors: [
      {
        status: 400,
        description: `Malformed body, or the skill is verified: &quot;This skill is verified; it needs no approval.&quot;
`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `The current revision differs from the one sent: &quot;This skill changed since the page loaded. Review it again.&quot;
`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/skills/install",
    alias: "installSkill",
    description: `Installs a skill by its slug from the ClawHub registry. The slug is the identifier returned in a SkillSearchResult. An optional version pins the installed version; when omitted the latest version is installed. Skills &amp; Tools spec C-3, C-13: with review_id the server publishes exactly the staged folder of that review, idempotently per review. An unverified skill needs a review while skill trust is ask (409 without one) and is refused (403) while trust is deny; trust is re-checked at publish.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: z.union([z.unknown(), z.unknown()]),
      },
    ],
    response: Skill,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `C-3: skill trust is deny and the skill is unverified: &quot;This skill is unverified, and unverified skills are set to Deny in Skills &amp; Tools. Nothing was installed.&quot;
`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Conflict. Codes: BUILTIN_NAME_RESERVED (the target name is a built-in skill), LOCAL_CHANGES_CONFIRMATION_REQUIRED (the installed skill has local changes; resend with replace_local_changes: true), SKILL_CHANGED (revision is the caller&#x27;s expected revision and the skill changed since it was read). Skills &amp; Tools C-3, C-13: an unverified skill under trust ask without review_id; the staged folder&#x27;s revision differs from the reviewed one (&quot;The skill changed after review. Review it again.&quot;); the review already failed or was cancelled (the same terminal answer again); the request names a different slug or owner_handle than the review staged (the same &quot;The skill changed after review. Review it again.&quot;). SKILL_PUBLISHER_AMBIGUOUS: without owner_handle, the slug is published by several publishers in the catalog; the screen sends the owner_handle of the picked search result.
`,
        schema: ErrorResponse,
      },
      {
        status: 410,
        description: `C-13: the review expired: &quot;This review expired. Open the skill again to review it.&quot;
`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Storage failure, before publication (error_stage names the failed stage) or after publication (a partial save; message names the undo).
`,
        schema: ConfigurationMutationFailureState,
      },
      {
        status: 502,
        description: `SKILL_CATALOG_FAILED: the skill catalog could not be reached, or answered with an error (its own message is quoted in error), or sent a package over the download limit. Nothing was installed. A local staging failure (disk, permissions) is a 502 without this code and with the storage text.
`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/skills/install/review",
    alias: "reviewSkillInstall",
    description: `Skills &amp; Tools spec C-13. Stages the skill (catalog slug and version, or upload reference) with the existing staging code without publishing it, and returns what the review screen shows. A staged review lives 15 minutes and is removed on expiry, on DELETE and after publish. review_id in the body is refused with 400. Before answering 200 the review runs the same checks Install runs on the staged folder (path rules, a valid SKILL.md, sizes, secret check), so Install is never offered for a package it would refuse.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: z.union([z.unknown(), z.unknown()]),
      },
    ],
    response: SkillInstallReview,
    errors: [
      {
        status: 400,
        description: `Bad request, or the staged package fails the install checks: code SAVE_CHECK_FAILED (or SECRET_IN_SKILL) with the reason; no review is recorded.
`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `The skill is blocked by registry moderation: &quot;skill &quot;&lt;slug&gt;&quot; is blocked by registry moderation&quot;. Nothing was staged. The trust setting never refuses the review: under Deny an unverified skill still opens its review (founder Q42 B, S-27); installing it is refused on POST /skills/install (C-3, S-28).
`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `SKILL_PUBLISHER_AMBIGUOUS: without owner_handle, the slug is published by several publishers in the catalog. Nothing was staged.
`,
        schema: ErrorResponse,
      },
      {
        status: 422,
        description: `The download does not match the catalog checksum: &quot;The downloaded skill does not match the catalog&#x27;s checksum. Nothing was installed.&quot;
`,
        schema: ErrorResponse,
      },
      {
        status: 502,
        description: `SKILL_CATALOG_FAILED: the skill catalog could not be reached, or answered with an error (its own message is quoted in error), or sent a package over the download limit. Nothing was installed. A local staging failure (disk, permissions) is a 502 without this code and with the storage text.
`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/skills/install/review/:review_id",
    alias: "getSkillInstallReviewStatus",
    description: `Skills &amp; Tools spec C-13. The review id is also the install operation&#x27;s id. The screen reads this after a lost Install answer. A terminal state is kept 15 minutes, then the record is removed.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "review_id",
        type: "Path",
        schema: z.string().min(1).max(128),
      },
    ],
    response: SkillInstallReviewStatus,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "delete",
    path: "/skills/install/review/:review_id",
    alias: "discardSkillInstallReview",
    description: `Skills &amp; Tools spec C-13. Discards the staged folder (&quot;Nothing was installed.&quot; is then true). Unknown or expired id → 404.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "review_id",
        type: "Path",
        schema: z.string().min(1).max(128),
      },
    ],
    response: z.void(),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/skills/marketplace",
    alias: "getSkillMarketplaceStatus",
    description: `Reports whether any skill marketplace registry is enabled. The SPA gates its skill-browse UI on this: when enabled is false, search and install-by-slug are unavailable (those endpoints return 409) and the UI offers only &quot;install from file&quot;.
`,
    requestFormat: "json",
    response: SkillMarketplaceStatus,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/skills/search",
    alias: "searchSkills",
    description: `Searches configured skill registries (e.g. ClawHub) for skills matching the query. Returns an array of marketplace results (not installed skills). Install a result by its slug via POST /skills/install.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "q",
        type: "Query",
        schema: z.string().min(1).max(256),
      },
      {
        name: "limit",
        type: "Query",
        schema: z.number().int().gte(1).lte(50).optional().default(20),
      },
    ],
    response: z.array(SkillSearchResult),
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Conflict — e.g. resource already exists.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Publication failed after storage changed; reports the actual persisted state. Revision is omitted when no live package remains.`,
        schema: ConfigurationMutationFailureState,
      },
      {
        status: 502,
        description: `Bad gateway — an upstream dependency (e.g. a skill registry) is unreachable or returned an error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/state",
    alias: "getAppState",
    description: `Returns onboarding status and optional diagnostic metadata. Available to all authenticated users.
`,
    requestFormat: "json",
    response: AppState,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "patch",
    path: "/state",
    alias: "patchAppState",
    description: `Partial update to application state. Currently only supports marking onboarding complete. CSRF-protected.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: z.object({ onboarding_complete: z.boolean() }).partial(),
      },
    ],
    response: AppState,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/stats/tokens",
    alias: "getTokenStats",
    description: `Aggregates token usage from SessionMeta.Stats across all session files for the requested period. period&#x3D;month means the current calendar month UTC. No dollar estimates — token counts only.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "period",
        type: "Query",
        schema: z
          .enum(["day", "week", "month", "all"])
          .optional()
          .default("month"),
      },
    ],
    response: TokenUsageSummary,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/status",
    alias: "getGatewayStatus",
    description: `Returns online status, agent/channel counts, daily cost, and the binary version.
Polled by the SPA StatusBar every 15 seconds.
`,
    requestFormat: "json",
    response: GatewayStatus,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/storage/stats",
    alias: "getStorageStats",
    description: `Returns session count, workspace size, and memory entry count. May include partial warnings if some agent stores could not be read.
`,
    requestFormat: "json",
    response: StorageStats,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/system/cli-detect",
    alias: "getHostCliDetect",
    description: `Reports, per external-CLI runner (claude-code/codex/opencode), whether the gateway process can locate its binary — searching $PATH first, then a curated per-OS well-known-install-location list — and returns the resolved absolute path plus which strategy found it. Read-only, idempotent, and unaudited (no subprocess spawned). The web app does not call this endpoint: Settings -&gt; Third-party agents receives the same detection result inside its own settings view and uses it to pre-fill a Program path that is not saved yet. Pure Go probe (no shell-out).
`,
    requestFormat: "json",
    response: CliDetect,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/system/cli-validate",
    alias: "postSystemCliValidate",
    description: `Stateless check of a caller-supplied external CLI program, used by Check CLI in Settings -&gt; Third-party agents: confirms the binary at cli_path actually runs and reports a version. It saves neither settings nor an agent. The version handshake (the same as POST /agents/{id}/runner/test) runs on the checked pathname with no second lookup — the only requirement is that the binary runs and returns a valid version-shaped response; no per-CLI identity/name match is performed. A signed-in person only (T11, RequirePersonSession): CLI-token, development-bypass and user-less requests get 403 before the body is read. Before anything starts, the shared program-file check (thirdpartycli.CheckProgramPath against the folders agents can write to) must accept cli_path: an absolute path whose final file, every link and every link&#x27;s folder lie outside the Omnipus home, agent homes, workspaces, mounts, the extra folders the sandbox lets agents write and the per-user temporary folder (unless it is the shared /tmp), under any spelling the volume treats as the same folder, and whose final file is a regular file (executable for the gateway user on Linux/macOS). When the list of those folders cannot be read in full, the candidate is refused with the check location_unverifiable. Ownership and writability of the program are the operator&#x27;s responsibility and are not checked. A refusal is classified &quot;path-not-allowed&quot; and nothing is spawned; an accepted candidate launches exactly the checked resolved file. An empty or whitespace-only cli_path is &quot;missing-binary&quot;; any other cli_path is checked exactly as given, surrounding whitespace included. Applies a dedicated rate limiter and a small per-caller in-flight concurrency cap, and emits one audit event {cli, resolved_path, reason} per call — validation spawns a caller-supplied path, unlike the unaudited cli-detect probe.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: CliValidateRequest,
      },
    ],
    response: CliValidateResponse,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `The caller is not a signed-in person: the request authenticated with the CLI token or the legacy environment token, the gateway is in development-bypass mode, or no configured user account is attached. Refused before the body is read; nothing is started. The ErrorResponse &#x60;code&#x60; is &quot;person_session_required&quot;, which tells this refusal apart from other 403s such as a CSRF failure.
`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/system/folders",
    alias: "listHostFolders",
    description: `Returns the directories directly inside &#x60;path&#x60;, each with a verdict on whether it may be mounted into a workspace.
It exists because a web page cannot open the native folder picker and learn a real filesystem path — the browser withholds it — so without a server-side listing the only way to add a mount is to type an absolute path from memory.
It exposes nothing new: post-ADR-062 reading is open, so an agent can already read anywhere on this machine. This gives the OPERATOR the same view. Admin-authenticated, read-only, and deliberately not reachable from any agent tool — an agent that wants a folder asks for it and the operator approves, rather than browsing for one itself.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "path",
        type: "Query",
        schema: z.string().optional(),
      },
    ],
    response: HostFolderListing,
    errors: [
      {
        status: 400,
        description: `The path was relative, malformed, or not a directory.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Missing or invalid bearer token.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `The path does not exist.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/tasks",
    alias: "listTasks",
    description: `Returns tasks in a workspace, filterable by status, agent, and surface. This is the unified task surface (Sprint 2) — it subsumes the former GTD /board/tasks listing. By default only top-level tasks (parent_task_id absent) and &#x60;surface: user&#x60; tasks are returned; use the filters to widen. Workspace-scoped.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "workspace_id",
        type: "Query",
        schema: z.string().optional(),
      },
      {
        name: "status",
        type: "Query",
        schema: z
          .enum(["inbox", "next", "in_progress", "blocked", "done", "failed"])
          .optional(),
      },
      {
        name: "agent_id",
        type: "Query",
        schema: z.string().optional(),
      },
      {
        name: "surface",
        type: "Query",
        schema: z.enum(["user", "heartbeat"]).optional(),
      },
      {
        name: "parent_task_id",
        type: "Query",
        schema: z.string().optional(),
      },
      {
        name: "limit",
        type: "Query",
        schema: z.number().int().lte(1000).optional().default(200),
      },
      {
        name: "offset",
        type: "Query",
        schema: z.number().int().optional().default(0),
      },
    ],
    response: z.array(Task),
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/tasks",
    alias: "createTask",
    description: `Creates a new task. Lands in &#x60;inbox&#x60; regardless of input (Detail #8 landing rule). Workspace-scoped (workspace_id required in the body). Website logins (&#x60;approved_login_references&#x60;) that were replaced or deleted, or that do not belong to the task&#x27;s agent and workspace, are refused with 400 &quot;The login you chose was replaced or deleted, or does not belong to this agent and workspace. Nothing was saved. Choose again.&quot;
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: TaskCreateRequest,
      },
    ],
    response: Task,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `The body carries &#x60;approved_login_references&#x60; and the caller is not a signed-in person (CLI token, or development-bypass mode). The ErrorResponse &#x60;code&#x60; is &quot;person_session_required&quot;. Nothing was changed. A body without that field is never refused for this reason (spec browser-agent-parity FR-051).
`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/tasks/:id",
    alias: "getTask",
    description: `Returns a single task by ID, including read-time rollup.`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: Task,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "patch",
    path: "/tasks/:id",
    alias: "updateTask",
    description: `Partially updates task fields (PATCH semantics — only provided fields change). Dragging a card to &#x60;in_progress&#x60; / Run is a status PATCH; there is no separate /start endpoint. Website logins (&#x60;approved_login_references&#x60;) that were replaced or deleted, or that do not belong to the task&#x27;s agent and workspace, are refused with 400 &quot;The login you chose was replaced or deleted, or does not belong to this agent and workspace. Nothing was saved. Choose again.&quot;
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: TaskUpdateRequest,
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: Task,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `The body carries &#x60;approved_login_references&#x60; and the caller is not a signed-in person (CLI token, or development-bypass mode). The ErrorResponse &#x60;code&#x60; is &quot;person_session_required&quot;. Nothing was changed. A body without that field is never refused for this reason (spec browser-agent-parity FR-051).
`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Conflict — e.g. resource already exists.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "delete",
    path: "/tasks/:id",
    alias: "deleteTask",
    description: `Deletes a task by ID.`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: z.void(),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/tasks/:id/dependencies",
    alias: "setTaskDependencies",
    description: `Replaces the task&#x27;s &#x60;blocked_by&#x60; set atomically. A write-time DAG cycle validator rejects self-edges and cycles (max depth 50). Returns the updated task.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: z.array(z.string()),
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: Task,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Conflict — e.g. resource already exists.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/tasks/:id/evidence",
    alias: "listTaskEvidence",
    description: `Returns every persisted EvidenceRecord for this task (ADR-049 D2, spec Part A §C) — one record per (criterion_id, attempt) machine-check execution, redacted and size-capped at write time. Read-only surface; evidence is written only by the evidence-ladder judge, never via this endpoint. Returns an empty array for a task with no machine checks.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: z.array(EvidenceRecord),
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/tasks/:id/restart",
    alias: "restartTask",
    description: `Restarts a standalone (non-plan-member) task previously stopped by the user (&#x60;status: failed&#x60;, &#x60;cancel_reason: stopped_by_user&#x60;) — the Play route (ADR-052 FR-026). Resets &#x60;attempt_count&#x60; to 0, clears &#x60;cancel_reason&#x60;, and transitions the task to &#x60;next&#x60; so the goal loop picks it up again. Rejected 409 when the task belongs to a plan (restart the plan instead, via POST /plans/{id}/restart, which re-runs its non-done members) or is not in a restartable state (not &#x60;failed&#x60;, or &#x60;failed&#x60; for a reason other than &#x60;stopped_by_user&#x60;).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: Task,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Conflict — e.g. resource already exists.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/tasks/:id/runs",
    alias: "listTaskRuns",
    description: `Returns every execution record (TaskRun) for a task, newest first (ADR-050 / task-run-history-spec §3.6) — the authoritative history list, independent of whether the task&#x27;s current trigger can still project a run&#x27;s occurrence_ms (a series whose schedule was edited still lists every past run). Retention-bounded (day-partitioned sweep with a keep-newest-day floor); full result strings. Read-only; no state change. Rate-limited by the same dedicated taskReadLimiter (240 requests/min) as GET /tasks/occurrences.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: z.array(TaskRun),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/tasks/:id/runs",
    alias: "runTaskNow",
    description: `Opens a new run for the task and dispatches it immediately (ADR-050 RD7 / task-run-history-spec §3.4). With &#x60;occurrence_ms&#x60;, runs that specific recurring occurrence (materialize-on-demand); without it, re-runs a normal/once task as a fresh run (prior runs are preserved). Idempotent per (task, occurrence_ms) against a concurrent scheduler fire. Returns 202 — the run executes asynchronously; observe progress via the task_run_status WS frame or GET /tasks/{id}/runs.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: z
          .object({ occurrence_ms: z.number().int().nullable() })
          .partial()
          .optional(),
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: z.void(),
    errors: [
      {
        status: 400,
        description: `Invalid task ID or request body.`,
        schema: z.void(),
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Task executor unavailable (gateway degraded).`,
        schema: z.void(),
      },
    ],
  },
  {
    method: "post",
    path: "/tasks/:id/stop",
    alias: "stopTask",
    description: `Cancels the task&#x27;s in-flight worker turn (if any, via the same cancellation path as a chat /cancel) and transitions the task to &#x60;failed&#x60; with a &#x60;stopped by user&#x60; result (SD-C5 — Stop/Clear may be optimistic client-side, as this cannot validation-fail). Rejected 400 when the task is already terminal (&#x60;done&#x60;/&#x60;failed&#x60;) or &#x60;blocked&#x60; (nothing running to stop).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: Task,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/tasks/:id/subtasks",
    alias: "listSubtasks",
    description: `Returns all subtasks (children with this parent_task_id).`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: z.array(Task),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/tasks/:id/todos",
    alias: "setTaskTodos",
    description: `Replaces the task&#x27;s &#x60;todos&#x60; array atomically (Tier-1 checklist; Detail #3 of the three-tier model). Returns the updated task.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: z.array(Todo),
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: Task,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/tasks/:id/verdicts",
    alias: "listTaskVerdicts",
    description: `Returns every judge_verdict transcript entry recorded for this task&#x27;s goal-loop attempts (ADR-049 D2, spec Part A §C / Round-1 Reconciliation R3), oldest first. Read from the task&#x27;s session transcript (the durable carrier — the live JudgeVerdictFrame WS push is the other, ephemeral carrier of the same shape). Returns an empty array for a task that has not yet been judged (e.g. no criteria, or no attempt has completed).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: z.array(JudgeVerdict),
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/tasks/occurrences",
    alias: "listTaskOccurrences",
    description: `Server-side occurrence expansion for the workspace calendar (Calendar Recurrence Redesign). Expands every recurring-capable trigger the scheduler would actually arm — non-terminal AND not &#x60;surface: heartbeat&#x60;, the same predicate &#x60;OnTaskUpserted&#x60; applies before registering a job — covering &#x60;rrule&#x60; (rrule-go, normalized per the Timezone Semantics DST policy). &#x60;tz&#x60; is the viewer&#x27;s IANA zone and is the day-boundary authority for bucketing — the &gt;3-occurrences-per-day threshold and &#x60;day_start_ms&#x60; are evaluated on days in this zone for every trigger flavor, regardless of each rule&#x27;s own &#x60;tz&#x60;. Range is half-open &#x60;[from_ms, to_ms)&#x60;. Responses are bucketed: spans ≤ 8×24h return raw instants for every day (Week/Day views); spans &gt; 8×24h return one &#x60;DayBucket&#x60; per query-tz day with more than 3 occurrences, raw instants for days with 3 or fewer (Month/overview views, D6). Capped at 500 instants per task per request plus a 10,000-computed- occurrence total iteration budget per task per request (arithmetic derivation, not iteration, for provably regular triggers); &#x60;truncated&#x60; signals either cap was hit. Tasks with zero occurrences in range are omitted; the result is &#x60;[]&#x60;, never null. Read-only; no state change. Rate-limited by a dedicated &#x60;taskReadLimiter&#x60; (240 requests/min), distinct from &#x60;configLimiter&#x60; and from the unthrottled task CRUD routes.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "workspace_id",
        type: "Query",
        schema: z.string(),
      },
      {
        name: "from_ms",
        type: "Query",
        schema: z.number().int(),
      },
      {
        name: "to_ms",
        type: "Query",
        schema: z.number().int(),
      },
      {
        name: "tz",
        type: "Query",
        schema: z.string(),
      },
    ],
    response: z.array(TaskOccurrenceSet),
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/tool-approvals/:approval_id",
    alias: "postToolApproval",
    description: `Answer a pending tool call approval (Skills &amp; Tools spec C-24, C-26): approve once, allow for a time (1h, 3h or 1d; a timed allowance for the agent named on the card, in memory only), deny, cancel, or, on a skill card, approve this version (with or without a time). The server accepts only an action listed in the card&#x27;s offered_actions. Effects run in order: (1) trust approval, (2) timed allowance, (3) release of the waiting call; the response reports what was stored (applied, expires_at). For an always-ask tool (today exactly set_channel_outbound; channels spec FR-038) allow_for is refused with 400 (today&#x27;s text) before the offered-actions rule and nothing is recorded; no approval of such a tool is ever remembered. An exact-action tool (environment_setup, request_mount, send_email, browser_evaluate, set_config) never offers allow_for; answering allow_for gets 409 and nothing is stored.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: ToolApprovalActionRequest,
      },
      {
        name: "approval_id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: ToolApprovalResponse,
    errors: [
      {
        status: 400,
        description: `Malformed body or unknown action; nothing stored. Texts: action allow (a screen from before the upgrade) → &quot;This choice is no longer offered. Choose Approve Once or a time limit.&quot;; allow_for or approve_version_allow_for without duration or with another value → &quot;Choose 1 hour, 3 hours or 1 day.&quot;; duration with any other action → &quot;A time limit applies only to Allow for.&quot;; allow_for for an always-ask tool → &quot;set_channel_outbound always asks for approval; it can be set to ask or deny, not allow&quot;.
`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Missing or invalid bearer token.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Approval ID not found; also an approval already answered or timed out (&quot;approval … not found&quot;). Nothing happens twice.
`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Nothing stored. The action is not in the card&#x27;s offered_actions (including allow_for for an exact-action tool): &quot;This choice is not available for this request.&quot; The re-check before any effect failed (C-24): &quot;The skill changed after this request.&quot; or &quot;This skill is now set to Deny.&quot;; the waiting call is refused with the same reason.
`,
        schema: ErrorResponse,
      },
      {
        status: 410,
        description: `Approval already resolved (FR-018).`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `The trust approval could not be stored (C-24 step 1): &quot;Could not save the approval. Nothing was changed.&quot; The card stays open for another answer until the approval times out.
`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/tools",
    alias: "getToolRegistry",
    description: `Returns all registered tools with name, description, scope, category, and source discriminator (builtin | mcp). Always returns an array — never null even when empty.
`,
    requestFormat: "json",
    response: z.array(ToolRegistryEntry),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/tools/builtin",
    alias: "getBuiltinToolsDeprecated",
    description: `This endpoint was removed in the central tool registry redesign. Always returns HTTP 404. Use GET /api/v1/tools instead.
`,
    requestFormat: "json",
    response: ErrorResponse,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Endpoint removed — use GET /api/v1/tools instead.
`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/tools/mcp",
    alias: "listMcpTools",
    description: `Returns all configured MCP servers with their status and tool metadata for the agent tool picker UI. Requires authentication.
`,
    requestFormat: "json",
    response: z.array(
      z
        .object({
          id: z.string(),
          name: z.string(),
          enabled: z.boolean(),
          command: z.string().optional(),
          args: z.array(z.string()).optional(),
        })
        .passthrough()
    ),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/tools/mcp",
    alias: "callMcpTool",
    description: `Calls a named tool on a specific MCP server and returns the result. Requires authentication. The tool and server must already be configured and enabled. Arguments are tool-specific.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: McpToolCallRequest,
      },
    ],
    response: z.object({ result: z.unknown(), error: z.string().optional() }),
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/upload",
    alias: "uploadFiles",
    description: `Streams multipart file uploads. Max file size per part: 100 MB. Data is streamed directly to disk; the full file is never buffered in memory. Returns HTTP 201 on success.

Routing fields (#1428 step 2, C1). The routing fields are session_id and workspace_id, taken from the query string and from multipart form fields that appear BEFORE the first file part (the routing prefix). At the first file part the prefix is frozen and checked; only then is the first file written. A routing form field that appears after a file part is refused with 400, code upload_routing_field_late; files already written by earlier parts of the same request stay where the checked prefix routed them (there is no whole-request no-write guarantee). A second, different value for an already-set routing field before the first file part is refused with 400, code upload_routing_conflict, and nothing is written; a repeated identical value is accepted.

Two destinations. With workspace_id each file is stored in that workspace&#x27;s media library exactly like a normal chat upload (ADR-051 Rev 4, #1449 D25, FR-016): the chat copy in workspaces/&lt;id&gt;/media/ (returned as a media://workspace/&lt;id&gt;/&lt;uuid&gt; ref) and the Library file under the workspace&#x27;s .library folder; no session is used or created. When both workspace_id and session_id are given, session_id must name a chat that belongs to that workspace, checked before any file is written: an unknown chat is 404; a chat in another workspace (or in no workspace) is 409, code upload_workspace_mismatch; a failure to read the chat&#x27;s metadata is 500. When the workspace library is unavailable the request fails with 503 and never falls back to the session path. Without workspace_id, session_id is required and files go to ~/.omnipus/uploads/{session_id}/ (legacy path). Workspace-only and session-only uploads keep their behaviour. Every error uses the standard ErrorResponse body.
`,
    requestFormat: "form-data",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: uploadFiles_Body,
      },
      {
        name: "session_id",
        type: "Query",
        schema: z.string().optional(),
      },
      {
        name: "workspace_id",
        type: "Query",
        schema: z.string().min(1).max(128).optional(),
      },
    ],
    response: UploadFilesResponse,
    errors: [
      {
        status: 400,
        description: `Bad request: a missing or invalid field, a routing form field after a file part (code upload_routing_field_late), or two different values for the same routing field (code upload_routing_conflict).
`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `session_id and workspace_id were both given and session_id names no chat. Nothing was stored.
`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `session_id and workspace_id were both given and the chat belongs to another workspace or to none (code upload_workspace_mismatch). Nothing was stored.
`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `The chat&#x27;s metadata could not be read while checking the session_id/workspace_id pair. Nothing was stored.
`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `The workspace media library is unavailable (workspace_id given). Nothing was stored and no session path was used instead.
`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/uploads/:session_id/:filename",
    alias: "serveUpload",
    description: `Serves a previously uploaded file by session ID and filename. Authentication is optional — browsers must be able to load image URLs directly from chat messages. Returns the file content with the appropriate Content-Type header.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "session_id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "filename",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: z.void(),
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/user-context",
    alias: "getUserContext",
    description: `Returns the current content of USER.md from the default workspace. This file holds workspace-level context about the user (background, preferences, etc.) that is prepended to agent prompts. Returns empty string when the file does not exist. Requires authentication.
`,
    requestFormat: "json",
    response: z.object({ content: z.string() }),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/user-context",
    alias: "putUserContext",
    description: `Replaces the entire content of USER.md in the default workspace with the provided string. Passing an empty string clears the file. The new content is returned in the response. Requires authentication.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: z.object({ content: z.string().max(262144) }),
      },
    ],
    response: z.object({ content: z.string() }),
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/version",
    alias: "getVersion",
    description: `Returns the gateway&#x27;s version string and embedded VCS revision SHA. Used by the frontend to detect version drift and prompt &quot;New version available&quot; (#110). No authentication required.
`,
    requestFormat: "json",
    response: VersionResponse,
    errors: [
      {
        status: 405,
        description: `Method not allowed.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/voice/provider",
    alias: "getVoiceProvider",
    description: `Reads the active voice provider config from the gateway and returns a small descriptor so the SPA can decide which voice widget variant to render in the agent edit slide-over (dropdown / free-text / disabled). Requires authentication. Returns 503 when the provider is misconfigured (e.g. credentials unavailable) — the SPA falls back to a &quot;Voice provider unavailable&quot; disabled widget per voice-provider-detect.ts.
`,
    requestFormat: "json",
    response: VoiceProvider,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Service unavailable — e.g. credential store locked.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/voice/transcribe",
    alias: "transcribeAudio",
    description: `Accepts a multipart/form-data audio file (field &quot;audio&quot;) captured by the chat composer mic and returns the transcribed text via the active Transcriber (FR-12.1). Responds 503 when no transcriber is configured. Requires authentication.
`,
    requestFormat: "form-data",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: z.object({ audio: z.instanceof(File) }).passthrough(),
      },
    ],
    response: TranscribeResponse,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Service unavailable — e.g. credential store locked.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/workspace/:agent_id/:path",
    alias: "getWorkspaceFile",
    description: `Serves the file at the given path within the agent&#x27;s workspace. Requires session-cookie-or-bearer authentication and ownership check. Returns 503 when the agent has no owner (ErrAgentOrphan). Path traversal beyond the agent workspace returns 403. Security headers: Referrer-Policy, Content-Security-Policy, X-Content-Type-Options. Files &gt; 1MB are streamed; smaller files are buffered.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "agent_id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "path",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: z.void(),
    errors: [
      {
        status: 400,
        description: `Invalid agent ID or missing file path.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Not authenticated.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Path outside agent workspace or access denied.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Agent or file not found.`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Agent has no owner and must be reassigned.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/workspaces",
    alias: "listWorkspaces",
    description: `Returns all workspaces, newest-first. Excludes archived workspaces by default. Use ?status&#x3D;archived to list archived workspaces or ?status&#x3D;all for everything. task_count is computed live from the GTD task store.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "status",
        type: "Query",
        schema: z.enum(["active", "archived", "all"]).optional(),
      },
    ],
    response: z.array(Workspace),
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/workspaces",
    alias: "createWorkspace",
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: WorkspaceCreateRequest,
      },
    ],
    response: Workspace,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/workspaces/:id",
    alias: "getWorkspace",
    description: `Reads the workspace and makes one idempotent main-chat preparation attempt for each currently eligible member. A preparation failure does not undo saved membership or fail the workspace read: that member has main_session_error instead of main_session_id. Repeating this read retries preparation after storage is repaired; unreadable or mismatched saved identities are never replaced.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: Workspace,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/workspaces/:id",
    alias: "updateWorkspace",
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: WorkspaceUpdateRequest,
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: Workspace,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Workspace membership or graph revision changed; or a built-in roster member was removed from the default workspace (the next boot would re-add it) — that refusal carries the machine-readable code builtin_roster_default with the message &quot;Built-in agents can&#x27;t be removed from this workspace&quot; and no writes occurred (workspace record, delegation and plan pause state all unchanged). A stale-revision conflict is the same status with NO code, so the two are distinguishable.
`,
        schema: z.void(),
      },
      {
        status: 500,
        description: `Storage failed; reports actual saved state.`,
        schema: ConfigurationMutationState,
      },
    ],
  },
  {
    method: "delete",
    path: "/workspaces/:id",
    alias: "deleteWorkspace",
    description: `The workspace record itself is removed atomically under a per-ID lock. Task-scan and channel-unbind cascade failures abort the whole delete (500) before that removal happens. A media-library cascade failure is detected AFTER the workspace record is already gone (best-effort cleanup step) — a genuine cascade failure (the media library could not be opened, or the manifest itself could not be updated) also returns 500, but unlike the two HARD steps above, the workspace itself has already been deleted by the time it is reported; a follow-up GET on the same id returns 404. A cascade outcome where the manifest was fully and correctly updated but a final on-disk cleanup step for an already-removed entry failed is NOT reported as a failure (204): every such leftover lives under the workspace&#x27;s own directory, which this same delete unconditionally removes immediately afterward, so it never survives the request.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "revision",
        type: "Query",
        schema: z.string().regex(/^[a-f0-9]{64}$/),
      },
    ],
    response: ConfigurationMutationState,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Workspace membership or graph revision changed, or the default workspace cannot be deleted; no authoritative delete occurred.`,
        schema: z.void(),
      },
      {
        status: 500,
        description: `Storage failed after the workspace record was removed; reports actual partial state.`,
        schema: ConfigurationMutationState,
      },
    ],
  },
  {
    method: "get",
    path: "/workspaces/:id/delegation",
    alias: "getWorkspaceDelegation",
    description: `Returns the per-workspace delegation graph (M5): the directed delegation edges plus the computed team node set. Returns 200 with an empty edges array when the workspace exists but has no delegation configured. Returns 404 when the workspace does not exist.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: WorkspaceDelegation,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/workspaces/:id/delegation",
    alias: "updateWorkspaceDelegation",
    description: `Replaces the workspace&#x27;s delegation edge set wholesale (full replace). Validates that every from_agent / to_agent resolves to a known agent, rejects multi-hop cycles (a self-edge is an ordinary edge and is permitted), and rejects depths above the global subturn ceiling. Returns the updated graph.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: WorkspaceDelegationUpdateRequest,
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: WorkspaceDelegation,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Workspace membership or graph revision changed; no writes occurred.`,
        schema: z.void(),
      },
      {
        status: 500,
        description: `Storage failed; reports actual saved state.`,
        schema: ConfigurationMutationState,
      },
    ],
  },
  {
    method: "get",
    path: "/workspaces/:id/instructions",
    alias: "getWorkspaceInstructions",
    description: `Returns the current content of the workspace&#x27;s AGENT.md (Workspace / Project Instructions) from workspaces/&lt;id&gt;/AGENT.md. This text is injected as a per-turn context layer for every agent acting in the workspace. Returns empty string when the file does not exist. Returns 404 when the workspace does not exist. Requires authentication.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: WorkspaceInstructionsResponse,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/workspaces/:id/instructions",
    alias: "putWorkspaceInstructions",
    description: `Replaces the entire content of the workspace&#x27;s AGENT.md (workspaces/&lt;id&gt;/AGENT.md) with the provided string. Passing an empty string clears the file. The new content is returned in the response. Returns 404 when the workspace does not exist. Requires authentication.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: WorkspaceInstructionsRequest,
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: ConfigurationMutationState,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 405,
        description: `Method not allowed.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Instructions revision changed; no writes occurred.`,
        schema: z.void(),
      },
      {
        status: 500,
        description: `Storage failed; reports actual saved state.`,
        schema: ConfigurationMutationFailureState,
      },
    ],
  },
  {
    method: "get",
    path: "/workspaces/:id/mail/:agentId/folders",
    alias: "listMailFolders",
    description: `Returns Inbox, Sent and Drafts (D5) for the (agent, workspace) mailbox with live IMAP counts (email-mail-view-spec §2.3). One IMAP session per request (round-1 MAJ-012); automatic panel refreshes never dial while the watcher is backing off — they return the saved error class plus next_attempt_at immediately (D29/R2-9). Identical concurrent refreshes coalesce so N tabs cost one IMAP login per tick. 502 carries a sanitized error class from the closed enum timeout|dns|connect_refused|auth_failed|tls|folder_missing|server_error in the body&#x27;s code field (MC-8); raw upstream text is logged server-side only.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "agentId",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "retry",
        type: "Query",
        schema: z.boolean().optional().default(false),
      },
      {
        name: "mode",
        type: "Query",
        schema: z.enum(["cache_first", "live"]).optional(),
      },
      {
        name: "refresh_mapping",
        type: "Query",
        schema: z.boolean().optional().default(false),
      },
      {
        name: "observer_id",
        type: "Query",
        schema: z.string().min(1).optional(),
      },
    ],
    response: MailFolderList,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Workspace, agent, or mailbox pair not found (getAgentMailbox precedent).`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Stale reference/cursor — the typed MailStaleReferenceError body (code&#x3D;stale_reference); the client refreshes the list view once.
`,
        schema: MailStaleReferenceError,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
      {
        status: 502,
        description: `Mail server unreachable — the body&#x27;s code field carries a sanitized error class from the closed enum (MC-8).
`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Not dialed: code&#x3D;backoff (automatic poll during backoff — body carries last_error_class + next_attempt_at, D29/R2-9) or code&#x3D;busy (cap-overflow queue timeout, MIN-003). The upstream enum in the 502 description is unchanged; busy/backoff are gateway-availability codes, not mail-server failure classes.
`,
        schema: MailUnavailableError,
      },
    ],
  },
  {
    method: "get",
    path: "/workspaces/:id/mail/:agentId/folders/:folder/messages",
    alias: "listMailMessages",
    description: `Envelope page for the folder (email-mail-view-spec §2.3). Messages are addressed folder-scoped (round-1 MAJ-005, D21); listings exclude \Deleted messages (round-2 MIN-005). Fetches never change flags (BODY.PEEK / EXAMINE — round-2 MAJ-003): nothing in the list path marks anything read. The round-1 unseen_only query parameter was dropped (round-2 OBS-001) — the watcher&#x27;s unseen_total is the only unread surface.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "agentId",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "folder",
        type: "Path",
        schema: z.enum(["inbox", "sent", "drafts"]),
      },
      {
        name: "limit",
        type: "Query",
        schema: z.number().int().optional().default(20),
      },
      {
        name: "before_uid",
        type: "Query",
        schema: z.number().int().optional(),
      },
      {
        name: "retry",
        type: "Query",
        schema: z.boolean().optional().default(false),
      },
      {
        name: "mode",
        type: "Query",
        schema: z.enum(["cache_first", "live"]).optional(),
      },
      {
        name: "refresh_mapping",
        type: "Query",
        schema: z.boolean().optional().default(false),
      },
      {
        name: "observer_id",
        type: "Query",
        schema: z.string().min(1).optional(),
      },
      {
        name: "search",
        type: "Query",
        schema: z.string().min(1).optional(),
      },
      {
        name: "cursor",
        type: "Query",
        schema: z.string().min(1).optional(),
      },
    ],
    response: MailMessagePage,
    errors: [
      {
        status: 400,
        description: `Unknown folder slug, malformed limit, or search+cursor together.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Workspace, agent, or mailbox pair not found.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Stale cursor/reference — the typed MailStaleReferenceError body; code&#x3D;stale_cursor restarts the list view once.
`,
        schema: MailStaleReferenceError,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
      {
        status: 502,
        description: `Mail server failure — sanitized error class in the body&#x27;s code field (MC-8).
`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Not dialed: code&#x3D;backoff (automatic poll during backoff — body carries last_error_class + next_attempt_at, D29/R2-9) or code&#x3D;busy (cap-overflow queue timeout, MIN-003). The upstream enum in the 502 description is unchanged; busy/backoff are gateway-availability codes, not mail-server failure classes.
`,
        schema: MailUnavailableError,
      },
    ],
  },
  {
    method: "get",
    path: "/workspaces/:id/mail/:agentId/folders/:folder/messages/:ref",
    alias: "getMailMessage",
    description: `Full message for the Mail panel read path (email-mail-view-spec §2.3). Never writes flags — the fetch is BODY.PEEK (round-2 MAJ-003). The ref is folder-scoped (round-1 MAJ-005, D21): uid form is always resolvable from a list row; mid form searches only the addressed folder, among non-\Deleted messages only (round-2 MIN-005 — a no-UIDPLUS server keeps the old copy of an edited draft in the folder with \Deleted and the same Message-ID), resolving multiple hits to the highest UID — never by INTERNALDATE (round-2 MIN-005). Draft actions resolve only inside drafts (MC-13).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "agentId",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "folder",
        type: "Path",
        schema: z.enum(["inbox", "sent", "drafts"]),
      },
      {
        name: "ref",
        type: "Path",
        schema: z.string().min(5),
      },
      {
        name: "retry",
        type: "Query",
        schema: z.boolean().optional().default(false),
      },
    ],
    response: MailMessage,
    errors: [
      {
        status: 400,
        description: `Malformed ref or failed Message-ID validation.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Message not found in the addressed folder (includes a pair with no mailbox; MC-13 — no body or folder leakage).`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Stale reference — the typed MailStaleReferenceError body (code&#x3D;stale_reference): the ref&#x27;s embedded folder epoch, pair or configuration generation no longer matches the live folder, refused on the same lease that would have served the fetch (correction I-03). The client refreshes the list once; the response never serves whatever the folder now holds under the old identity.
`,
        schema: MailStaleReferenceError,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
      {
        status: 502,
        description: `Mail server failure — sanitized error class in the body&#x27;s code field (MC-8).
`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Not dialed: code&#x3D;backoff (automatic poll during backoff — body carries last_error_class + next_attempt_at, D29/R2-9) or code&#x3D;busy (cap-overflow queue timeout, MIN-003). The upstream enum in the 502 description is unchanged; busy/backoff are gateway-availability codes, not mail-server failure classes.
`,
        schema: MailUnavailableError,
      },
    ],
  },
  {
    method: "get",
    path: "/workspaces/:id/mail/:agentId/folders/:folder/messages/:ref/attachments/:partIndex",
    alias: "getMailAttachment",
    description: `Streams one MIME attachment part (D28, email-mail-view-spec §2.3). Served with Content-Disposition: attachment always — an .html attachment is never inline (MC-42) — plus X-Content-Type-Options: nosniff, an extension-derived content type (extension decides, never the bytes nor the MIME part&#x27;s self-declared type), and the RFC 6266 dual-encoded filename from the sanitized MailAttachment.filename. No CSP on attachment responses (Library MV-13 second half). The download never changes flags.
This operation is the BROWSER-DOWNLOAD byte path only (mail-live-access-landing-order register rows 5/8; ADR correction I-05): attachment disposition, its existing filename/destination behaviour, and a streaming role that serves larger-than-preview files to the browser without ever becoming a preview source. The temporary viewer&#x27;s bytes come from the SEPARATE preview-purpose resource carried by MailAttachmentPreviewResponse.content_source.byte_url — token-bound to the minted grant, inline-disposition, no-store, capped at 25 MiB actual decoded bytes. One unlimited path shared by both purposes is forbidden: this endpoint must never serve as the preview source, and the preview endpoint must never serve as a browser download.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "agentId",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "folder",
        type: "Path",
        schema: z.enum(["inbox", "sent", "drafts"]),
      },
      {
        name: "ref",
        type: "Path",
        schema: z.string().min(5),
      },
      {
        name: "partIndex",
        type: "Path",
        schema: z.number().int(),
      },
      {
        name: "retry",
        type: "Query",
        schema: z.boolean().optional().default(false),
      },
    ],
    response: z.void(),
    errors: [
      {
        status: 400,
        description: `Malformed ref or part index.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Message or attachment part absent.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Stale reference — the typed MailStaleReferenceError body (code&#x3D;stale_reference): the ref failed its epoch/pair/generation validation on the same lease that would have streamed the part (correction I-03). No bytes are served against a recreated folder under an old identity.
`,
        schema: MailStaleReferenceError,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
      {
        status: 502,
        description: `Mail server failure — sanitized error class in the body&#x27;s code field (MC-8).
`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Not dialed: code&#x3D;backoff (automatic poll during backoff — body carries last_error_class + next_attempt_at, D29/R2-9) or code&#x3D;busy (cap-overflow queue timeout, MIN-003). The upstream enum in the 502 description is unchanged; busy/backoff are gateway-availability codes, not mail-server failure classes.
`,
        schema: MailUnavailableError,
      },
    ],
  },
  {
    method: "post",
    path: "/workspaces/:id/mail/:agentId/folders/:folder/messages/:ref/attachments/:partIndex/save-to-library",
    alias: "saveMailAttachmentToLibrary",
    description: `Explicit user-directed export of one attachment part into the workspace Library hierarchy mail → &lt;mailbox&gt; → &lt;year-month&gt; (ADR-20261001 &quot;Save-to-workspace request/response (F2)&quot; row; register rows 8/22 — W0 is the single publisher; correction M-02 reconciliation). The mailbox component, sanitized unique leaf name and save-time UTC month are SERVER-selected — no arbitrary save path and no overwrite switch; an existing name gets a numbered suffix, never an overwrite. This is NOT an attachment cache exception: the save is a normal Library write audited as mail.attachment_saved. The same save path serves the agent&#x27;s download_email_attachment result (F3) under its normal tool permission. The save mutation is never coalesced or replayed; a lost response resolves ONLY via the explicit same-token retry, which returns the prior receipt for an already-committed save — exactly one file (correction M-02). Refusals are typed errors with a safe reason and no invented path: missing mailbox/workspace authority, permission refusal (effective deny or declined ask), stale/deleted message or part (typed 409), over-cap bytes (413), filesystem policy, unsafe path, missing/broken root, parent-file conflict, exhausted names, disk full or failed transfer. Browser Download is a separate action and never a synonym for Save.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: MailAttachmentSaveRequest,
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "agentId",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "folder",
        type: "Path",
        schema: z.enum(["inbox", "sent", "drafts"]),
      },
      {
        name: "ref",
        type: "Path",
        schema: z.string().min(5),
      },
      {
        name: "partIndex",
        type: "Path",
        schema: z.number().int(),
      },
    ],
    response: MailAttachmentSaveResponse,
    errors: [
      {
        status: 400,
        description: `Malformed ref, part index or body.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Permission refusal — effective tool deny, declined/unattended ask, or missing workspace authority.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Message or attachment part absent, or workspace root missing/broken.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Stale reference — the typed MailStaleReferenceError body (code&#x3D;stale_reference): the ref failed its epoch/pair/generation validation on the lease that would perform the save. Nothing is written against a recreated folder under an old identity.
`,
        schema: MailStaleReferenceError,
      },
      {
        status: 413,
        description: `The part exceeds the 25 MiB decoded-byte cap — larger files are browser Download only.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Write/cleanup failure on the destination — no partial file is reported as saved; a cleanup failure after a refused write is surfaced, never logged away.
`,
        schema: ErrorResponse,
      },
      {
        status: 502,
        description: `Mail server failure while refetching the part — sanitized error class in the body&#x27;s code field (MC-8). A failed transfer leaves no partial file.
`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Not dialed: code&#x3D;backoff or code&#x3D;busy (same semantics as the read paths), with the optional typed reason field.
`,
        schema: MailUnavailableError,
      },
    ],
  },
  {
    method: "post",
    path: "/workspaces/:id/mail/:agentId/folders/:folder/messages/:ref/reply-context",
    alias: "getMailReplyContext",
    description: `Session-authenticated message subresource assembling reply/recipients and the quoted original (ADR-20261001 &quot;Reply / Reply all context (F5)&quot; row; register row 8 — W0 is the single publisher). Gateway and agent adapter call the ONE shared recipient rule (BuildReplyRecipients); the SPA consumes the result and implements no second recipient algorithm. reply &#x3D; sender/Reply-To only; reply_all &#x3D; To plus Cc (original To + Cc minus own address and primary, deduplicated, never the original Bcc). Produces current-compose state ONLY — never a server draft, never a body cache, never a send; the existing generated send payload remains the final human-reviewed recipient/body source. A stale response for a different message/mailbox is discarded by the consumer.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: MailReplyContextRequest,
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "agentId",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "folder",
        type: "Path",
        schema: z.enum(["inbox", "sent", "drafts"]),
      },
      {
        name: "ref",
        type: "Path",
        schema: z.string().min(5),
      },
    ],
    response: MailReplyContextResponse,
    errors: [
      {
        status: 400,
        description: `Malformed ref, unknown mode, or failed Message-ID validation.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Message not found in the addressed folder (no body or folder leakage).`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Stale reference — the typed MailStaleReferenceError body (code&#x3D;stale_reference): the ref failed its epoch/pair/generation validation on the lease that would assemble the context.
`,
        schema: MailStaleReferenceError,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
      {
        status: 502,
        description: `Mail server failure while reading the message — sanitized error class in the body&#x27;s code field (MC-8).
`,
        schema: ErrorResponse,
      },
      {
        status: 503,
        description: `Not dialed: code&#x3D;backoff or code&#x3D;busy (same semantics as the read paths), with the optional typed reason field.
`,
        schema: MailUnavailableError,
      },
    ],
  },
  {
    method: "post",
    path: "/workspaces/:id/mail/:agentId/folders/:folder/messages/:ref/seen",
    alias: "markMailMessageSeen",
    description: `Marks exactly the addressed message \Seen (FR-020, email-mail-view-spec §2.3). A GET of folders/messages never writes flags, so the flag write is its own endpoint (round-2 MAJ-003). Idempotent: an already-seen message is a no-op 204. This endpoint and agent read_message (D38) are the ONLY \Seen writers in the product; the watcher never writes flags (FR-023).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "agentId",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "folder",
        type: "Path",
        schema: z.enum(["inbox", "sent", "drafts"]),
      },
      {
        name: "ref",
        type: "Path",
        schema: z.string().min(5),
      },
    ],
    response: z.void(),
    errors: [
      {
        status: 400,
        description: `Malformed ref.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Message not found in the addressed folder.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Stale reference — the typed MailStaleReferenceError body (code&#x3D;stale_reference): the ref failed its epoch/pair/generation validation on the same lease that would have performed the flag write (correction I-03 — the flag write never lands against a recreated folder under an old identity).
`,
        schema: MailStaleReferenceError,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
      {
        status: 502,
        description: `Mail server failure — sanitized error class in the body&#x27;s code field (MC-8).
`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "put",
    path: "/workspaces/:id/mail/:agentId/folders/drafts/messages/:ref",
    alias: "updateMailDraft",
    description: `Panel edit (email-mail-view-spec §2.3): APPENDs the updated draft with the same Message-ID (round-1 MIN-004) and \Deleted-flags the old copy (FR-032). The body carries the viewed draft&#x27;s uidvalidity/uid; when the path ref is a uid: ref, body and path must agree — mismatch is 400, never silently accepted (round-2 MAJ-008.1/.6). Stale precondition (draft moved/renumbered) is 409 with body code stale_draft (MC-16). Attachment carry-over is by part reference (FR-035); keep_attachment_parts is required full-replace (D28). Audit event + rate limit (MC-20).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: MailDraftUpdateRequest,
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "agentId",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "ref",
        type: "Path",
        schema: z.string().min(5),
      },
    ],
    response: MailMessage,
    errors: [
      {
        status: 400,
        description: `Validation failure, or body uidvalidity/uid disagree with a uid-form path ref (round-2 MAJ-008.1/.6).
`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Draft gone (deleted elsewhere) or pair has no mailbox.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Stale precondition — the viewed draft no longer matches uidvalidity:uid; body code stale_draft; nothing mutated (MC-16).
`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
      {
        status: 502,
        description: `Mail server failure — sanitized error class in the body&#x27;s code field (MC-8).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "delete",
    path: "/workspaces/:id/mail/:agentId/folders/drafts/messages/:ref",
    alias: "discardMailDraft",
    description: `Panel discard: \Deleted-flags the draft; with UIDPLUS a UID EXPUNGE removes exactly the target UID, without UIDPLUS only \Deleted is stored (deferred expunge — FR-032, MC-17). A non-UID EXPUNGE is never issued by Omnipus. Audit event + rate limit (MC-20). Idempotency is not promised: an already-discarded draft is 404.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "agentId",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "ref",
        type: "Path",
        schema: z.string().min(5),
      },
    ],
    response: z.void(),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Draft gone or pair has no mailbox.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
      {
        status: 502,
        description: `Mail server failure — sanitized error class in the body&#x27;s code field (MC-8).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/workspaces/:id/mail/:agentId/folders/drafts/messages/:ref/send",
    alias: "sendMailDraft",
    description: `Panel send IS the approval (email-mail-view-spec §2.3): transmits the request&#x27;s content (never re-reads the draft as truth — round-1 MAJ-002), APPENDs to Sent (D18) and \Deleted-flags the draft (FR-032). Idempotent per draft Message-ID (round-2 MAJ-009, FR-021, MC-28): a repeat submit after a completed send returns the recorded first outcome — never a second transmission. Stale precondition is 409 stale_draft; an already-sent repeat whose recorded outcome is unavailable is also 409. Audit event + rate limit (MC-20).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: MailDraftSendRequest,
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "agentId",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "ref",
        type: "Path",
        schema: z.string().min(5),
      },
    ],
    response: MailSendResponse,
    errors: [
      {
        status: 400,
        description: `Validation failure — recipients, body bound, attachment caps, header injection, precondition disagreement.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Draft gone or pair has no mailbox.`,
        schema: ErrorResponse,
      },
      {
        status: 409,
        description: `Stale precondition (stale_draft, MC-16), or an already-sent repeat whose recorded outcome is unavailable (round-2 MAJ-009).
`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
      {
        status: 502,
        description: `Mail server failure — sanitized error class in the body&#x27;s code field (MC-8).`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/workspaces/:id/mail/:agentId/messages",
    alias: "sendMailMessage",
    description: `Human manual send (email-mail-view-spec §2.3): renders Markdown to sanitized multipart/alternative, appends the mailbox signature, sends via SMTP and APPENDs the Sent copy (D7/D18). Audit event + dedicated mailMutationLimiter rate limit (MC-20). Recipient cap 50 across To/Cc/Bcc after de-dup (MC-27); body bound 1 MiB (MC-22); attachments ≤ 10 files / ≤ 25 MiB total, checked pre-dial (MC-32). 429 with Retry-After when rate-limited.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: MailSendRequest,
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "agentId",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: MailSendResponse,
    errors: [
      {
        status: 400,
        description: `Validation failure — recipients, body bound, attachment caps, header injection.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Workspace, agent, or mailbox pair not found.`,
        schema: ErrorResponse,
      },
      {
        status: 429,
        description: `Rate limit exceeded.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
      {
        status: 502,
        description: `SMTP/IMAP upstream failure — sanitized error class in the body&#x27;s code field (MC-8); nothing transmitted on IMAP-side failure without a send.
`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/workspaces/:id/mail/summary",
    alias: "getWorkspaceMailSummary",
    description: `Per-mailbox watcher badge state (MailSummaryList) served from the watcher&#x27;s saved state files — this endpoint never dials IMAP (D29/R2-5, FR-033). Refreshed by the SPA every 60 s from this saved state (round-2 R2-5). A mailbox in error/backoff reports its class and next_attempt_at so the badge can say &quot;retrying at hh:mm&quot; (D29/R2-8); watcher_state ok never lies (round-2 MAJ-019).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: MailSummaryList,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Workspace not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/workspaces/:id/media",
    alias: "listWorkspaceMedia",
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: z.array(MediaLibraryEntry),
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/workspaces/:id/media/:media_id",
    alias: "getWorkspaceMedia",
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "media_id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: MediaLibraryEntry,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "delete",
    path: "/workspaces/:id/media/:media_id",
    alias: "deleteWorkspaceMedia",
    description: `Removes a single media-library entry (raw bytes + manifest entry) from the workspace library. Emits a media.delete audit event (FR-033). Idempotent against a concurrently-deleted entry (404 if not found). Returns the deleted entry&#x27;s projection — including a degraded-success case where the manifest entry was committed-removed but the final on-disk unlink of the already-quarantined file failed; from the client&#x27;s perspective the item is gone (a follow-up GET 404s) even though a 500 is not returned for it, so the body is the only signal of exactly what was deleted.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "media_id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: MediaLibraryEntry,
    errors: [
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/workspaces/:id/media/attachments",
    alias: "createWorkspaceMediaAttachment",
    description: `Verifies the referenced entry exists, increments its refcount, and returns the updated MediaLibraryEntry — the handler re-reads the entry after the increment so the response reflects the new refcount/last_refcount_seen_at rather than a stale pre-increment projection.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: z.object({ media_id: z.string().max(36).uuid() }).strict(),
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: MediaLibraryEntry,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/workspaces/:id/media/from-library",
    alias: "createWorkspaceMediaFromLibrary",
    description: `Turns a file of the workspace&#x27;s Library (its work tree) into a chat attachment. The file is found exactly as GET /library/{workspace_id}/download finds it: inside this workspace&#x27;s work tree only, never through a link that leaves it, and never one of the Library&#x27;s protected files. A final path component that is a symbolic link is refused, so no link is followed. If a media-library entry of this workspace already records this library_path and holds the same bytes (same SHA-256), that entry is reused and its refcount raised by one; no second copy is made. Otherwise the bytes are copied into the workspace media library with the same checks and the same 100 MB (104,857,600 bytes) limit as a chat upload, the entry records library_path (so a later Library rename follows it and a Library delete removes it), and its refcount is 1. The answer is the MediaLibraryEntry, re-read after the refcount change, the same answer as POST /workspaces/{id}/media/attachments; the chat then sends it by its id. The message carries a snapshot of the file as it was when attached: later Library edits do not change it. Error codes (the &#x60;code&#x60; field of ErrorResponse): library_path_invalid (400), library_path_outside (403), workspace_not_found (404), library_file_not_found (404), library_file_too_large (413). A body that fails schema validation is a 400 without a code. Messages never contain the path.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: z.object({ library_path: z.string().min(1).max(4096) }).strict(),
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: MediaLibraryEntry,
    errors: [
      {
        status: 400,
        description: `Invalid workspace ID or body (no code); library_path is empty after cleaning, absolute, contains a &quot;..&quot; segment, a backslash or a control character, has a file where a folder is expected, names something that is not a regular file (a device or pipe), or names a file the media library cannot store under its name (library_path_invalid).
`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `The path is outside the Library, answered as GET /library/{workspace_id}/download answers it: it resolves outside this workspace&#x27;s work tree (through a link or otherwise), names one of the Library&#x27;s protected files, or ends in a symbolic link (library_path_outside).
`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `The workspace does not exist (workspace_not_found), or nothing exists at library_path or it names a folder (library_file_not_found).
`,
        schema: ErrorResponse,
      },
      {
        status: 413,
        description: `The Library file is larger than the 100 MB chat upload limit (library_file_too_large).
`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/workspaces/:id/mounts",
    alias: "createWorkspaceMount",
    description: `FR-7.1/FR-5, ADR-063 D4/D6. Validates the name shape and uniqueness (400 on an invalid name, a collision with an existing mount, or a collision with an existing entry in work/; 400 also when host_path does not resolve to an existing, real, on-disk directory), resolves host_path to its realpath, and refuses (403) a target that IS or lies INSIDE $OMNIPUS_HOME (FR-7.5 — checked on the realpath-resolved target, so a symlink to it is refused too) — this is a policy refusal, not malformed input. Otherwise creates the mount and materialises it as a symlink under the workspace&#x27;s work/ directory. A target that is broad but not refused (the operator&#x27;s own home directory, the filesystem root, or a location that CONTAINS $OMNIPUS_HOME) still succeeds (201) but returns a non-empty &#x60;warning&#x60; (FR-7.4/FR-7.6) that names the folder and says that agents in this workspace can change files in all of it. Takes effect immediately for every agent on the workspace — no restart (FR-8.1).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: WorkspaceMountCreateRequest,
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: WorkspaceMountCreateResponse,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 403,
        description: `Insufficient permissions or CSRF validation failed.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "delete",
    path: "/workspaces/:id/mounts/:name",
    alias: "deleteWorkspaceMount",
    description: `FR-7.3/FR-8.6. Removes the mount&#x27;s symlink under work/ and its record from the workspace. The operator&#x27;s real folder at the mount&#x27;s host_path, and everything inside it, is never touched — only the symlink and the mount record are removed. Returns 404 both when id does not name a known workspace and when name does not name any mount on it. Takes effect immediately for every agent on the workspace — no restart (FR-8.1).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
      {
        name: "name",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: z.void(),
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/workspaces/:id/plans",
    alias: "listWorkspacePlans",
    description: `Returns every Plan whose workspace_id matches, newest-first by created_at, with &#x60;progress&#x60;/&#x60;plan_phase&#x60;/&#x60;failed_reason&#x60; server-computed (ADR-049 D1, mirrors the removed MilestoneListResponse).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: PlanListResponse,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/workspaces/:id/plans",
    alias: "createWorkspacePlan",
    description: `Creates a new Plan in &#x60;draft&#x60; state (ADR-049 D1). Member tasks are linked afterward via &#x60;Task.plan_id&#x60; (same-workspace FK, validated).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: PlanCreateRequest,
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: Plan,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "get",
    path: "/workspaces/:id/rooms",
    alias: "listWorkspaceRooms",
    description: `Spec K23 (FR-199). Landing 1 of the Omnipus system agent spec (omnipus-system-agent-spec.md). A storage or read failure is an explicit 500 with the error body, never 200 with an empty list (#1314).
`,
    requestFormat: "json",
    parameters: [
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: z.array(Room),
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
  {
    method: "post",
    path: "/workspaces/:id/rooms",
    alias: "createRoom",
    description: `Spec K24 (FR-161, FR-172). Landing 1 of the Omnipus system agent spec (omnipus-system-agent-spec.md); handler arrives with WU-15. The team room is never created through this route.
`,
    requestFormat: "json",
    parameters: [
      {
        name: "body",
        type: "Body",
        schema: RoomCreateRequest,
      },
      {
        name: "id",
        type: "Path",
        schema: z.string(),
      },
    ],
    response: Room,
    errors: [
      {
        status: 400,
        description: `Bad request — missing or invalid field.`,
        schema: ErrorResponse,
      },
      {
        status: 401,
        description: `Authentication required or credentials invalid.`,
        schema: ErrorResponse,
      },
      {
        status: 404,
        description: `Resource not found.`,
        schema: ErrorResponse,
      },
      {
        status: 422,
        description: `Validation failed — semantically invalid input.`,
        schema: ErrorResponse,
      },
      {
        status: 500,
        description: `Internal server error.`,
        schema: ErrorResponse,
      },
    ],
  },
]);

export const api = /* @__PURE__ */ new Zodios(endpoints);

export function createApiClient(baseUrl: string, options?: ZodiosOptions) {
  return new Zodios(baseUrl, endpoints, options);
}

// ── AsyncAPI WebSocket frame schemas ─────────────────────────────────────────
// Auto-generated from contracts/asyncapi.yaml components.schemas.
// Do not edit directly — re-run: node scripts/_gen-asyncapi-types.mjs
// These extend the REST schemas above with all WS frame types.

export const WsFrameType = z.enum(["auth", "message", "cancel", "redirect", "ping", "attach_session", "device_pairing_response", "session_started", "message_status", "token", "done", "error", "tool_call_start", "tool_call_result", "tool_result_projection", "subagent_start", "subagent_message", "subagent_state", "subagent_end", "task_status_changed", "task_run_status", "replay_message", "replay_error", "replay_provider_fallback", "rate_limit", "provider_retry", "provider_status", "context_window_notice", "provider_fallback", "media", "tool_approval_required", "tool_approval_resolved", "session_state", "system_overload", "replay_warning", "cancel_stage", "pong", "session_mode_update", "session_mode_updated", "device_pairing_request", "whatsapp_pairing", "whatsapp_pairing_subscribe", "notification_created", "notification_changed", "notification_deleted", "notification_cleared", "system_line", "browser_attach", "browser_input", "browser_control", "browser_detach", "browser_status", "browser_tab_action", "browser_tabs", "browser_viewport", "browser_webrtc_offer", "browser_webrtc_answer", "browser_webrtc_state", "browser_capture_hello", "browser_capture_offer", "browser_capture_answer", "browser_capture_control", "browser_video_health", "goal_status", "loop_status", "plan_status", "judge_verdict", "ask_user_question", "ask_user_answer", "browser_input_offer", "browser_input_answer", "browser_input_state", "browser_input_control_ack", "browser_handover_notice", "goal_outcome", "helper_event", "library_changed", "session_snapshot", "catch_up_complete", "user_message", "agent_created", "mail_panel_observer", "mail_panel_observer_ack", "mail_panel_observer_error", "secret_request", "secret_request_resolved", "attach_room", "room_snapshot", "room_entry", "room_member_state", "room_meta", "open_in_library", "chat_presence", "cancel_idle", "send_refused", "server_capabilities", "command_received", "turn_started"]);

export const HistoryEntryOrigin = z
  .object({
    position: z.string().min(47).max(47).regex(/^hp1_[A-Za-z0-9_-]{43}$/),
    entry_id: z.string().min(1).optional(),
    turn_id: z.string().min(1).optional(),
    timestamp: z.string().optional(),
  })
  .strict();

export const SessionHistoryState = z
  .object({
    status: z.enum(["available", "unavailable"]),
    reason: z.enum(["index_missing", "index_inconsistent", "catchup_limit", "storage_error", "projection_error"]).optional(),
    message: z.string().min(1).optional(),
  })
  .strict();

export const EffortRecord = z
  .object({
    chosen: z.string().max(32).optional(),
    sent: z.string().max(32).optional(),
    reason: z.enum(["mapped", "not_supported", "continuation", "rejected", "rejected_earlier", "extra_body"]).optional(),
    provider: z.string().optional(),
    model: z.string().optional(),
  })
  .strict();

export const RoomRef = z
  .object({
    room_id: z.string().min(1).max(128),
    room_name: z.string().min(1).max(80),
    request_id: z.string().min(1).max(128),
    role: z.enum(["request", "answer"]),
  })
  .strict();

export const WorkflowStart = z
  .object({
    workflow: z.enum(["W1", "W5", "W18"]),
    target_workspace_id: z.string().min(1).max(128).optional(),
  })
  .strict();

export const SecretRecipientDisplay = z
  .object({
    kind: z.enum(["provider_key", "mcp_env", "channel_credential", "mailbox_password", "agent_private", "program", "website_login", "website_step", "unbound"]),
    lines: z.array(z.string().min(1).max(500)).min(1).max(8),
    program_id: z.string().min(1).max(64).optional(),
  })
  .strict();

export const SecretRequestField = z
  .object({
    key: z.string().regex(/^[a-z][a-z0-9_]{0,31}$/),
    label: z.string().min(1).max(80),
    plain: z.boolean().optional(),
  })
  .strict();

export const SecretRequestFrame = z
  .object({
    type: z.literal("secret_request"),
    request_id: z.string().min(1).max(128),
    session_id: z.string().min(1).max(255),
    root_session_id: z.string().min(1).max(255).optional(),
    acting_agent_id: z.string().min(1).max(128),
    acting_agent_name: z.string().min(1).max(128),
    origin_label: z.string().min(1).max(200).optional(),
    workspace_id: z.string().min(1).max(128).optional(),
    owner: z
    .object({
      workspace_id: z.string().min(1).max(128),
      agent_id: z.string().min(1).max(128),
    })
    .strict().optional(),
    purpose: z.string().min(1).max(500),
    recipient: SecretRecipientDisplay,
    fields: z.array(SecretRequestField).min(0).max(8),
  })
  .strict();

export const SecretRequestResolvedFrame = z
  .object({
    type: z.literal("secret_request_resolved"),
    request_id: z.string().min(1).max(128),
    state: z.enum(["submitted", "cancelled", "stopped", "interrupted", "refused", "expired"]),
    session_id: z.string().min(1).max(255).optional(),
    root_session_id: z.string().min(1).max(255).optional(),
  })
  .strict();

export const SessionStateSecretRequest = z
  .object({
    request_id: z.string().min(1).max(128),
    session_id: z.string().min(1).max(255),
    root_session_id: z.string().min(1).max(255).optional(),
    state: z.enum(["pending", "submitted", "cancelled", "stopped", "interrupted", "refused", "expired"]),
    program_generation: z.number().int().min(1).optional(),
    continuation_unconfirmed: z.boolean().optional(),
    acting_agent_id: z.string().min(1).max(128),
    acting_agent_name: z.string().min(1).max(128),
    origin_label: z.string().min(1).max(200).optional(),
    workspace_id: z.string().min(1).max(128).optional(),
    owner: z
    .object({
      workspace_id: z.string().min(1).max(128),
      agent_id: z.string().min(1).max(128),
    })
    .strict().optional(),
    purpose: z.string().min(1).max(500),
    recipient: SecretRecipientDisplay,
    fields: z.array(SecretRequestField).min(0).max(8),
    reference_names: z.array(z.string().min(1).max(256)).max(8).optional(),
    updated_at: z.string(),
  })
  .strict();

export const RoomEntryAuthor = z
  .object({
    kind: z.enum(["user", "agent"]),
    agent_id: z.string().min(1).max(128).optional(),
  })
  .strict();

export const RoomDeliveryState = z
  .object({
    agent_id: z.string().min(1).max(128),
    request_id: z.string().min(1).max(128),
    state: z.enum(["recorded", "awaiting_approval", "admitted", "held", "working", "waiting_on_user", "answered", "refused", "failed", "interrupted", "unavailable", "cancelled", "unknown"]),
    reason: z.string().min(1).max(200).optional(),
  })
  .strict();

export const LibraryRef = z
  .object({
    workspace_id: z.string().min(1),
    path: z.string().min(1),
  })
  .strict();

export const MediaPart = z
  .object({
    type: z.enum(["image", "audio", "video", "file"]),
    url: z.string().min(1),
    filename: z.string().min(1),
    content_type: z.string().min(1),
    caption: z.string().optional(),
    page_number: z.number().int().min(1).optional(),
    library_ref: LibraryRef.optional(),
  })
  .strict();

export const MediaPreview = z
  .object({
    source_name: z.string().min(1),
    source_version: z.string().regex(/^[0-9a-f]{12}$/),
    page_count: z.number().int().min(1),
    first_page: z.number().int().min(1),
    last_page: z.number().int().min(1),
    outcome: z.enum(["complete", "partial", "unavailable"]),
    unavailable_reason: z.enum(["renderer_missing", "renderer_damaged", "renderer_failed", "storage_failed", "browser_missing", "platform_unsupported"]).optional(),
  })
  .strict();

export const RoomEntry = z
  .object({
    id: z.string().min(1).max(128),
    room_id: z.string().min(1).max(128),
    seq: z.number().int().min(1),
    client_message_id: z.string().min(1).max(128).optional(),
    author: RoomEntryAuthor,
    text: z.string().max(5242880),
    attachments: z.array(MediaPart).max(16).optional(),
    addressees: z.array(z.string().min(1).max(128)),
    after_pause: z.boolean(),
    deliveries: z.array(RoomDeliveryState),
    timestamp: z.string(),
  })
  .strict();

export const RoomEntryFrame = z
  .object({
    type: z.literal("room_entry"),
    room_id: z.string().min(1).max(128),
    seq: z.number().int().min(1),
    entry: RoomEntry,
  })
  .strict();

export const RoomMemberStateFrame = z
  .object({
    type: z.literal("room_member_state"),
    room_id: z.string().min(1).max(128),
    seq: z.number().int().min(1),
    delivery: RoomDeliveryState,
  })
  .strict();

export const AttachRoomFrame = z
  .object({
    type: z.literal("attach_room"),
    room_id: z.string().min(1).max(128),
    after_seq: z.number().int().min(0),
  })
  .strict();

export const RoomSnapshotFrame = z
  .object({
    type: z.literal("room_snapshot"),
    room_id: z.string().min(1).max(128),
    seq: z.number().int().min(0),
    entries: z.array(RoomEntry).max(10000),
    members: z.array(z.string().min(1).max(128)),
    muted: z.array(z.string().min(1).max(128)),
    member_states: z.array(RoomDeliveryState),
    paused: z.boolean(),
    generation: z.number().int().min(0),
    read_only_reason: z.string().min(1).max(200).optional(),
    allocated_cost_micro_usd: z.number().int().min(0),
    allocated_cost_unpriced: z.boolean(),
    complete: z.boolean(),
    has_older: z.boolean().optional(),
  })
  .strict();

export const RoomMetaFrame = z
  .object({
    type: z.literal("room_meta"),
    room_id: z.string().min(1).max(128),
    seq: z.number().int().min(1),
    members: z.array(z.string().min(1).max(128)),
    muted: z.array(z.string().min(1).max(128)),
    paused: z.boolean(),
    generation: z.number().int().min(0),
    read_only_reason: z.string().min(1).max(200).optional(),
    allocated_cost_micro_usd: z.number().int().min(0),
    allocated_cost_unpriced: z.boolean(),
    invitation_context_status: z.enum(["generating", "ready", "unavailable"]).optional(),
  })
  .strict();

export const ChatParticipant = z
  .object({
    kind: z.enum(["human", "agent"]),
    display_name: z.string().min(1).max(128),
    source: z.string().regex(/^[a-z][a-z0-9_-]{0,31}$/).optional(),
    agent: z
    .object({
      workspace_id: z.string().min(1).max(128),
      agent_id: z.string().min(1).max(128),
    })
    .strict().optional(),
  })
  .strict();

export const SendOrigin = z
  .object({
    kind: z.enum(["chat", "new_chat"]),
    session_id: z.string().min(1).max(255).optional(),
    new_chat_key: z.string().min(16).max(128).regex(/^[A-Za-z0-9_-]+$/).optional(),
  })
  .strict();

export const AuthFrame = z
  .object({
    type: z.literal("auth"),
    token: z.string().min(72).max(81).regex(/^omnipus_([a-f0-9]{8}_)?[a-f0-9]{64}$/),
  })
  .strict();

export const MessageFrameBase = z
  .object({
    workflow_start: WorkflowStart.optional(),
    type: z.literal("message"),
    client_message_id: z.string().min(1).max(128).optional(),
    content: z.string().max(5242880),
    session_id: z.string().min(1).max(255).optional(),
    origin: SendOrigin.optional(),
    recipient: z
    .object({
      workspace_id: z.string().min(1).max(128),
      agent_id: z.string().min(1).max(128),
    })
    .strict().optional(),
    agent_id: z.string().min(1).max(128).optional(),
    media: z.array(z.string().min(1).max(256)).max(16).optional(),
    auto_approve: z.boolean().nullable().optional(),
    metadata: z
    .object({
      model_name: z.string().min(1).max(256).optional(),
      provider: z.string().min(1).max(64).optional(),
      reasoning_effort: z.string().min(1).max(32).optional(),
      workspace_id: z.string().min(1).max(128).optional(),
      workspace_setup_kickoff: z.boolean().optional(),
    })
    .passthrough().optional(),
  })
  .strict();

export const MessageFrame = MessageFrameBase.refine((v) => ((typeof v["content"] === "string" && v["content"].length >= 1)) || ((Array.isArray(v["media"]) && v["media"].length >= 1)), {
  message: "does not satisfy the schema's anyOf constraint",
});

// ── Validation policy note (mirrors MessageFrame.yaml) ────────────────────────
// Outer MessageFrame is .strict(): unknown top-level keys are rejected (a
// server-added field surfaces as a visible schema failure, debuggable).
// The nested `metadata` object is intentionally .passthrough(): it is the
// wire's forward-compat extension channel. Adding a new optional metadata
// field server-side must NOT break already-shipped SPA clients — strict()
// would. Drift on a *newly required* metadata field is caught by the
// W2-29 outbound validator (src/lib/ws.ts) the moment the server starts
// requiring it. Inbound, the dev-mode console.debug in
// src/lib/ws.ts::_parseServerFrame lists any extra metadata keys so
// drift is grep-able even though strict-validation is off.
// See contracts/components/schemas/MessageFrame.yaml for the full rationale.

export const CancelFrame = z
  .object({
    type: z.literal("cancel"),
    session_id: z.string().min(1).max(255),
    origin: SendOrigin.optional(),
    client_frame_id: z.string().min(1).max(128).optional(),
    scope: z.enum(["session", "tree"]).optional(),
    shown: z
    .object({
      turn_id: z.string().min(1).max(1024).optional(),
      message_id: z.string().min(1).max(1024).optional(),
      code_points: z.number().int().min(0),
    })
    .strict().optional(),
  })
  .strict();

export const RedirectFrame = z
  .object({
    type: z.literal("redirect"),
    session_id: z.string().min(1).max(255),
    origin: SendOrigin.optional(),
    client_frame_id: z.string().min(1).max(128).optional(),
    instruction: z.string().min(1).max(16384).regex(/\S/),
  })
  .strict();

export const PingFrame = z
  .object({
    type: z.literal("ping"),
  })
  .strict();

export const PongFrame = z
  .object({
    type: z.literal("pong"),
  })
  .strict();

export const ChatPresenceFrame = z
  .object({
    type: z.literal("chat_presence"),
    session_id: z.string().min(1).max(255),
    watching: z.boolean(),
  })
  .strict();

export const AttachSessionFrame = z
  .object({
    type: z.literal("attach_session"),
    session_id: z.string().min(1).max(255),
    history_limit: z.number().int().min(20).max(100).optional(),
    history_min_rows: z.number().int().min(1).max(100).optional(),
    since_seq: z.number().int().min(1).optional(),
    boot_id: z.string().optional(),
    ack_attention: z.boolean().optional(),
    attention_bound: z.number().int().min(0).optional(),
  })
  .strict();

export const DevicePairingResponseFrame = z
  .object({
    type: z.literal("device_pairing_response"),
    device_id: z.string().min(1),
    decision: z.enum(["approve", "reject"]),
  })
  .strict();

export const SessionStartedFrame = z
  .object({
    type: z.literal("session_started"),
    session_id: z.string().min(1),
    agent_id: z.string().optional(),
    client_message_id: z.string().min(1).max(128).optional(),
    recovered: z.boolean().optional(),
    seq: z.number().int().min(1).optional(),
    boot_id: z.string().optional(),
  })
  .strict();

export const MessageStatusFrame = z
  .object({
    type: z.literal("message_status"),
    session_id: z.string().min(1).max(255),
    client_message_id: z.string().min(1).max(128),
    state: z.enum(["received", "working", "failed", "discarded", "held"]),
    reason: z.literal("stopped_before_delivery").optional(),
    seq: z.number().int().min(1).optional(),
  })
  .strict();

export const TokenFrame = z
  .object({
    room_ref: RoomRef.optional(),
    type: z.literal("token"),
    session_id: z.string().min(1).max(255),
    content: z.string().max(65536),
    agent_id: z.string().optional(),
    reply_to_message_id: z.string().min(1).optional(),
    reply_to_participant: ChatParticipant.optional(),
    turn_id: z.string().optional(),
    message_id: z.string().optional(),
    goal_id: z.string().optional(),
    replace: z.boolean().optional(),
    seq: z.number().int().min(1).optional(),
  })
  .strict();

export const DoneStats = z
  .object({
    tokens: z.number().min(0).optional(),
    session_tokens_total: z.number().int().min(0).optional(),
    cost: z.number().min(0).optional(),
    duration_ms: z.number().min(0).optional(),
    frames_emitted: z.number().min(0).optional(),
    orphan_count: z.number().min(0).optional(),
    duplicate_tool_call_id_count: z.number().min(0).optional(),
    truncated_result_count: z.number().min(0).optional(),
    replay_error: z.boolean().optional(),
    turn_failed: z.boolean().optional(),
    truncated: z.boolean().optional(),
    truncation_reason: z.enum(["cancelled", "max_output_tokens"]).optional(),
    effort: EffortRecord.optional(),
    reasoning_tokens: z.number().int().min(0).optional(),
  })
  .passthrough();

export const DoneFrame = z
  .object({
    room_ref: RoomRef.optional(),
    type: z.literal("done"),
    session_id: z.string().min(1),
    stats: DoneStats.optional(),
    turn_id: z.string().optional(),
    message_id: z.string().optional(),
    goal_id: z.string().optional(),
    seq: z.number().int().min(1).optional(),
  })
  .strict();

export const LLMError = z
  .object({
    code: z.enum(["media_unsupported", "media_too_large", "provider_rejected", "request_too_large", "provider_auth_failed", "rate_limited", "quota_billing", "network", "provider_stalled", "provider_empty_reply", "content_policy", "context_too_long", "tool_args", "tool_call_truncated", "schema", "agent_not_configured", "workspace_unavailable", "model_unavailable", "model_retired", "needs_provider", "model_unassigned", "turn_canceled", "turn_timed_out", "judge_time_limit", "judge_conclusion_failed", "delegated_task_limit", "context_window_unknown", "bad_model", "provider_request_rejected", "model_route_unavailable", "external_cli_invalid_args", "external_cli_model_unavailable", "external_cli_needs_signin", "external_cli_failed", "external_cli_turn_limit", "external_cli_upstream_refused", "provider_error", "agent_request_limit", "tool_assembly_duplicate", "transcript_save_failed", "reply_not_saved", "goal_state_unavailable", "external_cli_not_found", "external_cli_invalid_config", "model_list_unavailable", "delegation_not_resumable", "unknown"]),
    message: z.string().min(1).max(4096),
    retryable: z.boolean(),
    provider_says: z.string().min(1).max(2000).optional(),
    failure_class: z.enum(["network", "api"]).optional(),
    detail: z.string().max(2048).optional(),
    facts: z
    .object({
      provider: z.string().max(256).optional(),
      model: z.string().max(256).optional(),
      request_id: z.string().max(256).optional(),
      http_status: z.number().int().optional(),
      host: z.string().min(1).max(253).optional(),
    })
    .strict().optional(),
    message_assembled: z.boolean().optional(),
  })
  .strict();

export const LLMErrorReplay = z
  .object({
    code: z.enum(["media_unsupported", "media_too_large", "provider_rejected", "request_too_large", "provider_auth_failed", "rate_limited", "quota_billing", "network", "provider_stalled", "provider_empty_reply", "content_policy", "context_too_long", "tool_args", "tool_call_truncated", "schema", "agent_not_configured", "workspace_unavailable", "model_unavailable", "model_retired", "needs_provider", "model_unassigned", "turn_canceled", "turn_timed_out", "judge_time_limit", "judge_conclusion_failed", "delegated_task_limit", "context_window_unknown", "bad_model", "provider_request_rejected", "model_route_unavailable", "external_cli_invalid_args", "external_cli_model_unavailable", "external_cli_needs_signin", "external_cli_failed", "external_cli_turn_limit", "external_cli_upstream_refused", "provider_error", "agent_request_limit", "tool_assembly_duplicate", "transcript_save_failed", "reply_not_saved", "goal_state_unavailable", "external_cli_not_found", "external_cli_invalid_config", "model_list_unavailable", "delegation_not_resumable", "unknown"]),
    message: z.string().min(1).max(4096),
    retryable: z.boolean(),
    message_assembled: z.boolean().optional(),
    facts: z
    .object({
      host: z.string().min(1).max(253).optional(),
    })
    .strict().optional(),
    provider_says: z.string().min(1).max(2000).optional(),
    failure_class: z.enum(["network", "api"]).optional(),
  })
  .strict();

export const ErrorFrame = z
  .object({
    type: z.literal("error"),
    session_id: z.string().max(255).optional(),
    message: z.string().min(1).max(4096),
    client_message_id: z.string().min(1).max(128).optional(),
    first_message_error: z.enum(["not_saved", "delivery_unknown", "answer_not_started"]).optional(),
    payload: z
    .object({
      llm_error: LLMError,
    })
    .strict().optional(),
    seq: z.number().int().min(1).optional(),
  })
  .strict();

export const ToolCallStartFrame = z
  .object({
    history_origin: HistoryEntryOrigin.optional(),
    type: z.literal("tool_call_start"),
    session_id: z.string().min(1).max(255),
    tool: z.string().min(1).max(128),
    call_id: z.string().min(1),
    params: z.record(z.unknown()),
    parent_call_id: z.string().optional(),
    agent_id: z.string().optional(),
    seq: z.number().int().min(1).optional(),
  })
  .strict();

export const TruncatedResult = z
  .object({
    _truncated: z.literal(true),
    original_size_bytes: z.number().int(),
    preview: z.string(),
  })
  .strict();

export const MarshalErrorResult = z
  .object({
    _marshal_error: z.string().min(1),
  })
  .strict();

export const ToolResultRef = z
  .object({
    _ref: z.literal(true),
    ref: z.string().min(1).max(128),
    original_size_bytes: z.number().int().min(0),
    preview: z.string(),
  })
  .strict();

export const HistoryResultPreview = z
  .object({
    _history_preview: z.literal(true),
    original_size_bytes: z.number().int().min(51201),
    preview: z.string().max(4096),
  })
  .strict();

export const BashSessionResult = z
  .object({
    sessionId: z.string().min(1),
    status: z.string().min(1),
    exitCode: z.number().int().optional(),
    output: z.string().optional(),
    startedAt: z.number().int().min(1).optional(),
  })
  .strict();

export const CreateImageResult = z
  .object({
    path: z.string().min(1),
    shown: z.boolean(),
    library_ref: LibraryRef.optional(),
    saved_as: z.enum(["PNG", "JPEG", "WebP"]).optional(),
  })
  .strict();

export const DelegationFailure = z
  .object({
    error: z.literal("delegation_denied"),
    reason: z.string().min(1),
    policy: z.enum(["trust_set", "mode", "depth"]),
    tool: z.string().min(1),
    target_agent_id: z.string().optional(),
  })
  .strict();

export const FileExistsRefusal = z
  .object({
    error: z.literal("file_exists"),
    reason: z.string().min(1),
    tool: z.string().min(1),
    path: z.string().min(1),
  })
  .strict();

export const PermissionDenied = z
  .object({
    error: z.literal("permission_denied"),
    message: z.string().min(1),
    tool: z.string().min(1),
    reason: z.string().min(1),
    permanent: z.boolean(),
    code: z.literal("protected_internal_file").optional(),
  })
  .strict();

export const ToolAssemblyDuplicate = z
  .object({
    error: z.literal("tool_assembly_duplicate"),
    message: z.string().min(1),
  })
  .strict();

export const ToolArgumentRefusal = z
  .object({
    error: z.literal("tool_arguments_too_large"),
    reason: z.string().min(1),
    tool: z.string().min(1).max(128),
    size_chars: z.number().int().min(1),
    cap_chars: z.number().int().min(1),
  })
  .strict();

export const ImageFailed = z
  .object({
    error: z.literal("image_failed"),
    kind: z.enum(["not_set_up", "sign_in_again", "no_credit", "plan_used_up", "refused", "connection_dropped", "other"]),
    reason: z.string().min(1),
    message: z.string().min(1),
    tool: z.string().min(1),
  })
  .strict();

export const ToolResultRecallMark = z
  .object({
    error: z.literal("tool_result_recall_mark"),
    tool: z.string().min(1).max(64),
    tool_call_id: z.string().min(1).max(64),
    archive_line: z.number().int().min(0),
    size_chars: z.number().int().min(1),
    turn: z.number().int().min(1),
    content_state: z.enum(["capped", "emptied"]),
    hint: z.string().min(1),
  })
  .strict();

export const ToolCallResultFrame = z
  .object({
    history_origin: HistoryEntryOrigin.optional(),
    type: z.literal("tool_call_result"),
    session_id: z.string().min(1).max(255),
    tool: z.string().min(1).max(128),
    call_id: z.string().min(1),
    result: z.unknown(),
    status: z.enum(["success", "error", "cancelled"]),
    duration_ms: z.number().int().optional(),
    error: z.string().optional(),
    parent_call_id: z.string().optional(),
    agent_id: z.string().optional(),
    seq: z.number().int().min(1).optional(),
  })
  .strict();

export const SubagentStartFrame = z
  .object({
    history_origin: HistoryEntryOrigin.optional(),
    type: z.literal("subagent_start"),
    session_id: z.string().min(1),
    span_id: z.string().min(1),
    parent_call_id: z.string().min(1),
    task_label: z.string().max(100),
    agent_id: z.string().optional(),
    child_session_id: z.string().optional(),
    seq: z.number().int().min(1).optional(),
  })
  .strict();

export const SubagentEndFrame = z
  .object({
    history_origin: HistoryEntryOrigin.optional(),
    type: z.literal("subagent_end"),
    session_id: z.string().min(1),
    span_id: z.string().min(1),
    status: z.enum(["success", "error", "cancelled", "interrupted", "timeout", "parked"]),
    duration_ms: z.number().int().optional(),
    final_result: z.string().optional(),
    reason: z.enum(["parent_timeout", "parent_cancelled", "parent_done_early", "unknown"]).optional(),
    agent_id: z.string().optional(),
    parent_call_id: z.string().optional(),
    message: z.string().optional(),
    seq: z.number().int().min(1).optional(),
  })
  .strict();

export const SubagentMessageFrame = z
  .object({
    history_origin: HistoryEntryOrigin.optional(),
    type: z.literal("subagent_message"),
    session_id: z.string().min(1),
    child_session_id: z.string().optional(),
    span_id: z.string().min(1),
    message_id: z.string().min(1),
    kind: z.enum(["progress", "checkpoint", "artifact", "blocker", "question", "error", "handback", "steer", "respond", "goal_status", "not_delivered"]),
    text: z.string().optional(),
    pct: z.number().int().min(0).max(100).optional(),
    correlation_id: z.string().optional(),
    sender_identity: z.string().min(1),
    untrusted_origin: z.boolean(),
    created_at: z.string(),
    seq: z.number().int().min(1).optional(),
  })
  .strict();

export const SubagentStateFrame = z
  .object({
    history_origin: HistoryEntryOrigin.optional(),
    type: z.literal("subagent_state"),
    session_id: z.string().min(1),
    child_session_id: z.string().optional(),
    span_id: z.string().min(1),
    state: z.enum(["queued", "running", "needs_input", "stopped", "completed", "failed"]),
    control_receipt: z
    .object({
      seq: z.number().int().min(0),
      control_id: z.string().min(1),
      verb: z.enum(["steer", "stop", "stop_all", "redirect", "resume", "respond", "clear_goal"]),
      state: z.enum(["queued", "delivered", "applied", "superseded"]),
      accepted_at: z.string(),
      delivered_at: z.string().optional(),
      applied_at: z.string().optional(),
      superseded_at: z.string().optional(),
      superseded_by_seq: z.number().int().min(0).optional(),
      reason: z.string().optional(),
      released_control_ids: z.array(z.string()).optional(),
    })
    .strict().optional(),
    created_at: z.string(),
    seq: z.number().int().min(1).optional(),
  })
  .strict();

export const TaskStatusChangedFrame = z
  .object({
    type: z.literal("task_status_changed"),
    session_id: z.string().min(1),
    task_id: z.string().min(1),
    status: z.enum(["inbox", "next", "in_progress", "blocked", "done", "failed"]),
    agent_id: z.string().optional(),
  })
  .strict();

export const TaskRunStatusFrame = z
  .object({
    type: z.literal("task_run_status"),
    task_id: z.string().min(1),
    run_id: z.string().min(1),
    occurrence_ms: z.number().int().nullable().optional(),
    status: z.enum(["in_progress", "done", "failed", "skipped"]),
  })
  .strict();

export const ReplayMessageFrame = z
  .object({
    history_origin: HistoryEntryOrigin.optional(),
    room_ref: RoomRef.optional(),
    type: z.literal("replay_message"),
    session_id: z.string().min(1),
    content: z.string(),
    content_original_size_bytes: z.number().int().min(65537).optional(),
    role: z.enum(["user", "assistant", "system", "turn_canceled"]),
    id: z.string().optional(),
    reply_to_message_id: z.string().min(1).optional(),
    participant: ChatParticipant.optional(),
    reply_to_participant: ChatParticipant.optional(),
    attachments: z.array(z
    .object({
      type: z.enum(["image", "audio", "video", "file"]),
      path: z.string(),
      size: z.number().int(),
      mime_type: z.string(),
    })
    .strict()).optional(),
    timestamp: z.string().optional(),
    agent_id: z.string().optional(),
    model: z.string().max(256).optional(),
    turn_id: z.string().optional(),
    goal_id: z.string().optional(),
    truncated: z.boolean().optional(),
    truncation_reason: z.enum(["cancelled", "max_output_tokens"]).optional(),
    client_message_id: z.string().optional(),
    input_disposition: z
    .object({
      message_id: z.string().min(1).max(255),
      client_message_id: z.string().min(1).max(128).optional(),
      state: z.literal("discarded"),
      reason: z.literal("stopped_before_delivery"),
    })
    .strict().optional(),
    seq: z.number().int().min(1).optional(),
    terminal_outcome: z.boolean().optional(),
    effort: EffortRecord.optional(),
    turn_reasoning_tokens: z.number().int().min(0).optional(),
  })
  .strict();

export const ReplayErrorFrame = z
  .object({
    history_origin: HistoryEntryOrigin.optional(),
    type: z.literal("replay_error"),
    session_id: z.string().min(1),
    entry_id: z.string(),
    timestamp: z.string(),
    kind: z.enum(["rate_limit", "error"]),
    message: z.string().min(1),
    agent_id: z.string().optional(),
    seq: z.number().int().min(1).optional(),
    payload: z
    .object({
      llm_error: LLMErrorReplay,
    })
    .strict().optional(),
  })
  .strict();

export const ToolResultProjectionFrame = z
  .object({
    type: z.literal("tool_result_projection"),
    session_id: z.string().min(1).max(255),
    tool_call_id: z.string().min(1),
    archive_line: z.number().int().min(0),
    content_state: z.enum(["capped", "emptied"]),
    mark: z.string().max(2048).optional(),
    seq: z.number().int().min(1).optional(),
  })
  .strict();

export const RateLimitFrame = z
  .object({
    type: z.literal("rate_limit"),
    session_id: z.string(),
    scope: z.enum(["agent", "channel", "global"]),
    resource: z.string().min(1),
    policy_rule: z.string().min(1),
    retry_after_seconds: z.number().min(0),
    agent_id: z.string().optional(),
    tool: z.string().max(128).optional(),
    seq: z.number().int().min(1).optional(),
  })
  .strict();

export const ProviderRetryFrameBase = z
  .object({
    type: z.literal("provider_retry"),
    session_id: z.string().min(1).max(255),
    child_session_id: z.string().min(1).max(255).optional(),
    agent_id: z.string().min(1).max(255).optional(),
    turn_id: z.string().min(1).max(128),
    provider: z.string().min(1).max(256),
    model: z.string().min(1).max(256),
    retry_at: z.string(),
    retry_after_seconds: z.number().int().min(1),
    sent_at: z.string(),
    attempt: z.number().int().min(2),
    max_attempts: z.number().int().min(1),
    error_code: z.string().max(64),
    reason: z.enum(["dns_failure", "connection_refused", "network_unreachable", "tls_failure", "timed_out", "connection_dropped", "http_status", "invalid_response", "unknown"]).optional(),
    http_status: z.number().int().optional(),
    text: z.string().min(1).max(4096),
    provider_says: z.string().min(1).max(2000).optional(),
    seq: z.number().int().min(1).optional(),
  })
  .strict();

export const ProviderRetryFrame = ProviderRetryFrameBase.refine((v) => (v["child_session_id"] !== undefined && v["agent_id"] !== undefined) || ((v["child_session_id"] === undefined) && (v["agent_id"] === undefined)), {
  message: "does not satisfy the schema's anyOf constraint",
});

export const ProviderStatusFrameBase = z
  .object({
    type: z.literal("provider_status"),
    session_id: z.string().min(1).max(255),
    child_session_id: z.string().min(1).max(255).optional(),
    agent_id: z.string().min(1).max(255).optional(),
    turn_id: z.string().min(1).max(128),
    state: z.enum(["waiting", "responding", "recovered", "ended"]),
    sent_at: z.string(),
    silent_since: z.string().optional(),
    stall_at: z.string().optional(),
    attempt: z.number().int().min(1).optional(),
    max_attempts: z.number().int().min(1).optional(),
    retries: z.number().int().min(1).optional(),
    seq: z.number().int().min(1).optional(),
  })
  .strict();

export const ProviderStatusFrame = ProviderStatusFrameBase.refine((v) => (v["child_session_id"] !== undefined && v["agent_id"] !== undefined) || ((v["child_session_id"] === undefined) && (v["agent_id"] === undefined) && (v["state"] === undefined || ["waiting","responding","recovered"].includes(v["state"]))), {
  message: "does not satisfy the schema's anyOf constraint",
});

export const ContextWindowNoticeFrameNotice = z
  .object({
    kind: z.enum(["provider_retry", "mid_turn"]),
    message: z.string().min(1).max(2048),
  })
  .strict();

export const ContextWindowNoticeFrame = z
  .object({
    history_origin: HistoryEntryOrigin.optional(),
    type: z.literal("context_window_notice"),
    session_id: z.string().min(1).max(255),
    turn_id: z.string().min(1).max(128),
    agent_id: z.string().min(1).max(128),
    entry_id: z.string().min(1).max(128),
    timestamp: z.string(),
    notice: ContextWindowNoticeFrameNotice,
    seq: z.number().int().min(1).optional(),
  })
  .strict();

export const ProviderFallbackFrame = z
  .object({
    type: z.literal("provider_fallback"),
    session_id: z.string().min(1).max(255),
    turn_id: z.string().min(1).max(128),
    answered_model: z.string().min(1).max(256),
    unavailable_model: z.string().min(1).max(256),
    unavailable_code: z.enum(["rate_limited", "model_retired", "model_not_found"]),
    text: z.string().min(1).max(4096),
    provider_says: z.string().min(1).max(2000).optional(),
    failure_class: z.enum(["network", "api"]).optional(),
    seq: z.number().int().min(1).optional(),
  })
  .strict();

export const ProviderFallbackNote = z
  .object({
    history_origin: HistoryEntryOrigin.optional(),
    type: z.literal("replay_provider_fallback"),
    session_id: z.string().min(1).max(255),
    entry_id: z.string().min(1).max(128),
    timestamp: z.string(),
    turn_id: z.string().min(1).max(128).optional(),
    answered_model: z.string().min(1).max(256).optional(),
    unavailable_model: z.string().min(1).max(256).optional(),
    unavailable_code: z.enum(["rate_limited", "model_retired", "model_not_found"]).optional(),
    message: z.string().min(1).max(4096),
    provider_says: z.string().min(1).max(2000).optional(),
    failure_class: z.enum(["network", "api"]).optional(),
  })
  .strict();

export const LibraryChangedFrame = z
  .object({
    type: z.literal("library_changed"),
    workspace_id: z.string().min(1),
    path: z.string().optional(),
    reason: z.string().max(64).optional(),
  })
  .strict();

export const MediaFrame = z
  .object({
    history_origin: HistoryEntryOrigin.optional(),
    type: z.literal("media"),
    session_id: z.string().min(1),
    parts: z.array(MediaPart).min(0).max(32),
    tool_call_id: z.string().min(1).optional(),
    presentation: z.enum(["inline", "page_thumbnails"]).optional(),
    preview: MediaPreview.optional(),
    seq: z.number().int().min(1).optional(),
  })
  .strict();

export const OpenInLibraryFrame = z
  .object({
    type: z.literal("open_in_library"),
    session_id: z.string().min(1).max(255),
    call_id: z.string().min(1),
    request_id: z.string().min(32).max(32).regex(/^[0-9a-f]{32}$/),
    workspace_id: z.string().min(1),
    path: z.string().min(1),
  })
  .strict();

export const CommandSegmentInfo = z
  .object({
    segment_index: z.number().int().min(0),
    command_text: z.string().min(1),
    resolved_binary: z.string().optional(),
    args: z.array(z.string()).optional(),
    classification: z.enum(["read", "write", "read_write", "none"]).optional(),
    path: z.string().optional(),
    network_required: z.boolean().optional(),
    suggested_prefix: z.string().optional(),
    prefix_available: z.boolean().optional(),
  })
  .strict();

export const ToolApprovalSkill = z
  .object({
    key: z.string().min(1),
    name: z.string().min(1),
    display_name: z.string(),
    revision: z.string().regex(/^[a-f0-9]{64}$/),
    unverified: z.boolean(),
    open_checks: z.array(z.enum(["permission", "trust"])).min(1).refine((items) => new Set(items).size === items.length, { message: "items must be unique" }),
  })
  .strict();

export const ToolApprovalRequiredFrame = z
  .object({
    root_session_id: z.string().min(1).max(255).optional(),
    acting_agent_name: z.string().min(1).max(128).optional(),
    origin_label: z.string().min(1).max(200).optional(),
    room_ref: RoomRef.optional(),
    type: z.literal("tool_approval_required"),
    approval_id: z.string().min(1),
    tool_call_id: z.string().min(1),
    tool_name: z.string().min(1).max(128),
    args: z.record(z.unknown()),
    agent_id: z.string().min(1),
    session_id: z.string().min(1),
    turn_id: z.string().min(1),
    expires_in_ms: z.number().int().min(0).max(86400000),
    workspace_id: z.string().min(1).max(128).optional(),
    segments: z.array(CommandSegmentInfo).optional(),
    offered_actions: z.array(z.enum(["allow_once", "allow_for", "deny", "cancel", "approve_version", "approve_version_allow_for"])).min(1).refine((items) => new Set(items).size === items.length, { message: "items must be unique" }),
    allow_durations: z.array(z.enum(["1h", "3h", "1d"])).refine((items) => new Set(items).size === items.length, { message: "items must be unique" }),
    skill: ToolApprovalSkill.optional(),
  })
  .strict();

export const ToolApprovalResolvedFrame = z
  .object({
    root_session_id: z.string().min(1).max(255).optional(),
    type: z.literal("tool_approval_resolved"),
    approval_id: z.string().min(1),
    state: z.enum(["approved", "denied_user", "denied_timeout", "denied_cancel", "denied_restart", "denied_batch_short_circuit"]),
    session_id: z.string().min(1).optional(),
  })
  .strict();

export const AskUserQuestionCard = z
  .object({
    card_id: z.string().min(1),
    session_id: z.string().min(1),
    agent_id: z.string(),
    room_ref: RoomRef.optional(),
    origin_label: z.string().min(1).max(200).optional(),
    status: z.enum(["pending", "answered", "cancelled"]),
    created_at: z.string(),
    default_safe_at: z.string().optional(),
    auto_resolved: z.array(z.string()).max(10).optional(),
    questions: z.array(z
    .object({
      header: z.string().min(1).max(16),
      question: z.string().min(1).max(500),
      options: z.array(z
      .object({
        label: z.string().min(1).max(80),
        description: z.string().max(200).optional(),
      })
      .strict()).min(2).max(6),
      multi_select: z.boolean().optional(),
      recommended: z.string().max(80).optional(),
      default_safe: z.boolean().optional(),
      context: z.string().max(4000).optional(),
    })
    .strict()).min(1).max(10),
    answers: z.array(z
    .object({
      header: z.string().min(1).max(16),
      question: z.string().min(1).max(500),
      selected: z.array(z.string().max(80)).max(6).optional(),
      free_text: z.string().max(2000).optional(),
      auto_default: z.boolean(),
    })
    .strict()).max(10).optional(),
  })
  .strict();

export const AskUserQuestionFrame = z
  .object({
    history_origin: HistoryEntryOrigin.optional(),
    type: z.literal("ask_user_question"),
    card: AskUserQuestionCard,
  })
  .strict();

export const AskUserAnswerFrame = z
  .object({
    type: z.literal("ask_user_answer"),
    card_id: z.string().min(1),
    session_id: z.string().min(1),
    cancel: z.boolean().optional(),
    answers: z.array(z
    .object({
      header: z.string().min(1).max(16),
      selected: z.array(z.string().max(80)).max(6).optional(),
      free_text: z.string().max(2000).optional(),
      auto_default: z.boolean().optional(),
    })
    .strict()).max(10).optional(),
  })
  .strict();

export const SessionStatePendingApproval = z
  .object({
    tool_call_id: z.string().min(1),
    turn_id: z.string().min(1),
    args: z.record(z.unknown()),
    segments: z.array(CommandSegmentInfo).optional(),
    root_session_id: z.string().min(1).max(255).optional(),
    acting_agent_name: z.string().min(1).max(128).optional(),
    origin_label: z.string().min(1).max(200).optional(),
    room_ref: RoomRef.optional(),
    approval_id: z.string().min(1),
    session_id: z.string().min(1),
    tool_name: z.string().min(1).max(128),
    agent_id: z.string().min(1),
    expires_in_ms: z.number().int().min(0).max(86400000),
    workspace_id: z.string().min(1).max(128).optional(),
    offered_actions: z.array(z.enum(["allow_once", "allow_for", "deny", "cancel", "approve_version", "approve_version_allow_for"])).min(1).refine((items) => new Set(items).size === items.length, { message: "items must be unique" }),
    allow_durations: z.array(z.enum(["1h", "3h", "1d"])).refine((items) => new Set(items).size === items.length, { message: "items must be unique" }),
    skill: ToolApprovalSkill.optional(),
  })
  .strict();

export const SessionStateActiveTurn = z
  .object({
    turn_id: z.string(),
    agent_id: z.string(),
    started_at: z.string(),
  })
  .strict();

export const TurnStartedFrame = z
  .object({
    type: z.literal("turn_started"),
    session_id: z.string().min(1).max(255),
    active_turn: SessionStateActiveTurn,
  })
  .strict();

export const SessionStateFrame = z
  .object({
    history_state: SessionHistoryState.optional(),
    secret_requests: z.array(SessionStateSecretRequest).max(1000).optional(),
    type: z.literal("session_state"),
    user_id: z.string(),
    pending_approvals: z.array(SessionStatePendingApproval).max(1000),
    pending_asks: z.array(AskUserQuestionCard).max(64).optional(),
    session_id: z.string().optional(),
    session_tokens_total: z.number().int().min(0).optional(),
    attention_bound: z.number().int().min(0).optional(),
    auto_approve_modifier: z.boolean().nullable().optional(),
    active_turn: SessionStateActiveTurn.optional(),
    boot_id: z.string().optional(),
    emitted_at: z.string(),
    emitted_at_ms: z.number().int().min(0).optional(),
  })
  .strict();

export const SystemOverloadFrame = z
  .object({
    type: z.literal("system_overload"),
    session_id: z.string().min(1),
    message: z.string().optional(),
  })
  .strict();

export const ReplayWarningStats = z
  .object({
    duplicate_tool_call_id_count: z.number().int().optional(),
  })
  .passthrough();

export const ReplayWarningFrame = z
  .object({
    type: z.literal("replay_warning"),
    session_id: z.string().min(1),
    message: z.string().min(1),
    stats: ReplayWarningStats.optional(),
  })
  .strict();

export const CancelStageFrame = z
  .object({
    type: z.literal("cancel_stage"),
    session_id: z.string().min(1),
    stage: z.enum(["graceful", "hard", "detached"]),
    reached: z.array(z.string()).optional(),
    unreachable: z.array(z
    .object({
      id: z.string().min(1),
      reason: z.string(),
    })
    .strict()).optional(),
    skipped_newer_generation: z.array(z.string()).optional(),
    skipped_terminal: z.array(z.string()).optional(),
    partial: z.boolean().optional(),
    seq: z.number().int().min(1).optional(),
  })
  .strict();

export const CancelIdleFrame = z
  .object({
    type: z.literal("cancel_idle"),
    session_id: z.string().min(1).max(255),
  })
  .strict();

export const SendRefusedFrame = z
  .object({
    type: z.literal("send_refused"),
    reason: z.enum(["wrong_chat", "origin_malformed", "origin_unverified", "frame_malformed"]),
    refused_frame: z.enum(["message", "redirect", "cancel"]),
    session_id: z.string().min(1).max(255).optional(),
    origin: SendOrigin.optional(),
    client_message_id: z.string().min(1).max(128).optional(),
    client_frame_id: z.string().min(1).max(128).optional(),
  })
  .strict();

export const ServerCapabilitiesFrame = z
  .object({
    type: z.literal("server_capabilities"),
    send_origin: z.literal(true),
  })
  .strict();

export const CommandReceivedFrame = z
  .object({
    type: z.literal("command_received"),
    command: z.enum(["redirect", "cancel"]),
    client_frame_id: z.string().min(1).max(128),
    session_id: z.string().min(1).max(255),
  })
  .strict();

export const SessionModeUpdateFrame = z
  .object({
    type: z.literal("session_mode_update"),
    session_id: z.string().min(1),
    auto_approve: z.boolean().nullable(),
  })
  .strict();

export const SessionModeUpdatedFrame = z
  .object({
    type: z.literal("session_mode_updated"),
    session_id: z.string().min(1),
    auto_approve_effective: z.boolean(),
  })
  .strict();

export const DevicePairingRequestFrame = z
  .object({
    type: z.literal("device_pairing_request"),
    device_id: z.string().min(1),
    fingerprint: z.string().optional(),
    pairing_code: z.string().optional(),
    device_name: z.string().optional(),
    session_id: z.string().optional(),
  })
  .strict();

export const WhatsAppPairingFrame = z
  .object({
    request_id: z.string().min(1).max(128).optional(),
    session_id: z.string().min(1).max(255).optional(),
    type: z.literal("whatsapp_pairing"),
    channel_id: z.string().min(1),
    status: z.enum(["waiting", "code", "linked", "timeout", "error", "stopped"]),
    qr: z.string().optional(),
    message: z.string().optional(),
  })
  .strict();

export const WhatsAppPairingSubscribeFrame = z
  .object({
    request_id: z.string().min(1).max(128).optional(),
    session_id: z.string().min(1).max(255).optional(),
    type: z.literal("whatsapp_pairing_subscribe"),
    channel_id: z.string().min(1),
    active: z.boolean(),
  })
  .strict();

export const NotificationTargetBase = z
  .object({
    screen: z.enum(["chat", "task", "plan", "agent", "providers_settings", "performance_settings", "knowledge_base"]),
    workspace_id: z.string().min(1).optional(),
    session_id: z.string().min(1).optional(),
    task_id: z.string().min(1).optional(),
    run_id: z.string().min(1).optional(),
    plan_id: z.string().min(1).optional(),
    agent_id: z.string().min(1).optional(),
    root_path: z.string().min(1).optional(),
    collection_id: z.string().min(1).optional(),
    provider_id: z.string().min(1).optional(),
  })
  .strict();

export const NotificationTarget = NotificationTargetBase.refine((v) => ((v["screen"] === undefined || ["chat"].includes(v["screen"])) && v["session_id"] !== undefined) || ((v["screen"] === undefined || ["task"].includes(v["screen"])) && v["workspace_id"] !== undefined && v["task_id"] !== undefined) || ((v["screen"] === undefined || ["plan"].includes(v["screen"])) && v["workspace_id"] !== undefined && v["plan_id"] !== undefined) || ((v["screen"] === undefined || ["agent"].includes(v["screen"])) && v["agent_id"] !== undefined) || ((v["screen"] === undefined || ["providers_settings","performance_settings"].includes(v["screen"]))) || ((v["screen"] === undefined || ["knowledge_base"].includes(v["screen"])) && v["workspace_id"] !== undefined && v["root_path"] !== undefined && v["collection_id"] !== undefined), {
  message: "does not satisfy the schema's anyOf constraint",
});

export const Notification = z
  .object({
    id: z.string().min(1),
    type: z.enum(["approval_requested", "question_asked", "goal_paused", "task_started", "task_finished", "task_failed", "schedule_finished", "schedule_failed", "goal_reached", "goal_given_up", "provider_unreachable", "provider_error", "provider_quota_exhausted", "provider_rate_limited", "provider_connections_failing", "connection_restored", "resources_low", "concurrency_reduced", "knowledge_drift"]),
    category: z.enum(["needs_you", "tasks_plans", "system_wide"]),
    severity: z.enum(["info", "success", "warning", "error", "needs_you"]),
    title: z.string().min(1),
    body: z.string().optional(),
    read: z.boolean(),
    resolved_at_ms: z.number().int().optional(),
    created_at_ms: z.number().int(),
    updated_at_ms: z.number().int().optional(),
    revision: z.number().int().min(0),
    workspace_id: z.string().optional(),
    target: NotificationTarget,
    provider_id: z.string().optional(),
    provider: z.string().optional(),
    affected_chat_count: z.number().int().min(0).optional(),
    causes: z.array(z
    .object({
      provider: z.string(),
      reason: z.enum(["dns_failure", "connection_refused", "network_unreachable", "tls_failure", "timed_out", "connection_dropped", "http_status", "invalid_response", "unknown"]),
    })
    .strict()).max(10).optional(),
    causes_omitted: z.number().int().min(0).optional(),
    agent_id: z.string().optional(),
  })
  .strict();

export const NotificationCreatedFrame = z
  .object({
    type: z.literal("notification_created"),
    notification: Notification,
    popup: z.boolean(),
  })
  .strict();

export const NotificationChangedFrame = z
  .object({
    type: z.literal("notification_changed"),
    change: z.enum(["updated", "read", "resolved"]),
    notification: Notification,
  })
  .strict();

export const NotificationDeletedFrame = z
  .object({
    type: z.literal("notification_deleted"),
    id: z.string().min(1),
    revision: z.number().int().min(0),
  })
  .strict();

export const NotificationClearedFrame = z
  .object({
    type: z.literal("notification_cleared"),
    cleared_ids: z.array(z.string().min(1)).min(1).refine((items) => new Set(items).size === items.length, { message: "items must be unique" }),
    revision: z.number().int().min(0),
  })
  .strict();

export const BrowserAttachFrame = z
  .object({
    type: z.literal("browser_attach"),
    session_id: z.string().min(1).max(255),
    agent_id: z.string().min(1).max(128),
    input_mode: z.enum(["websocket", "dedicated"]).optional(),
  })
  .strict();

export const BrowserInputFrame = z
  .object({
    type: z.literal("browser_input"),
    kind: z.enum(["mouse_move", "mouse_down", "mouse_up", "wheel", "key_down", "key_up", "text", "navigate", "navigate_back", "reload", "stop_loading"]),
    x: z.number().optional(),
    y: z.number().optional(),
    capture_width: z.number().min(1).max(16384).optional(),
    capture_height: z.number().min(1).max(16384).optional(),
    button: z.enum(["none", "left", "middle", "right", "back", "forward"]).optional(),
    delta_x: z.number().optional(),
    delta_y: z.number().optional(),
    key: z.string().max(64).optional(),
    code: z.string().max(64).optional(),
    key_code: z.number().int().min(0).max(255).optional(),
    text: z.string().max(8192).optional(),
    modifiers: z.number().int().min(0).max(15).optional(),
    url: z.string().max(2048).optional(),
    input_epoch: z.number().int().min(0).max(9007199254740991).optional(),
    control_epoch: z.number().int().min(0).max(9007199254740991).optional(),
    reliable_seq: z.number().int().min(1).max(9007199254740991).optional(),
    hover_seq: z.number().int().min(1).max(9007199254740991).optional(),
    gesture_barrier: z.number().int().min(0).max(9007199254740991).optional(),
  })
  .strict();

export const BrowserControlFrame = z
  .object({
    type: z.literal("browser_control"),
    action: z.enum(["take", "release"]),
    input_epoch: z.number().int().min(0).max(9007199254740991).optional(),
    control_epoch: z.number().int().min(0).max(9007199254740991).optional(),
  })
  .strict();

export const BrowserDetachFrame = z
  .object({
    type: z.literal("browser_detach"),
    session_id: z.string().max(255).optional(),
  })
  .strict();

export const BrowserStatusFrame = z
  .object({
    type: z.literal("browser_status"),
    state: z.enum(["attached", "idle", "controlling", "released", "detached", "error"]),
    message: z.string().max(512).optional(),
    controller: z.string().max(128).optional(),
    controlled_by_other: z.boolean().optional(),
    control_only: z.boolean().optional(),
    session_id: z.string().optional(),
    operation_only: z.boolean().optional(),
  })
  .strict();

export const BrowserViewportFrame = z
  .object({
    type: z.literal("browser_viewport"),
    session_id: z.string().optional(),
    agent_id: z.string().optional(),
    width: z.number().int().min(1).max(8192),
    height: z.number().int().min(1).max(8192),
    device_scale_factor: z.number().min(1).max(3).optional(),
    input_epoch: z.number().int().min(0).max(9007199254740991).optional(),
    control_epoch: z.number().int().min(0).max(9007199254740991).optional(),
  })
  .strict();

export const BrowserTabActionFrame = z
  .object({
    type: z.literal("browser_tab_action"),
    session_id: z.string().max(255).optional(),
    agent_id: z.string().max(128).optional(),
    action: z.enum(["switch", "close", "open"]),
    index: z.number().int().min(0).optional(),
    input_epoch: z.number().int().min(0).max(9007199254740991).optional(),
    control_epoch: z.number().int().min(0).max(9007199254740991).optional(),
  })
  .strict();

export const BrowserTabsFrame = z
  .object({
    type: z.literal("browser_tabs"),
    session_id: z.string().max(255).optional(),
    active_index: z.number().int().min(0),
    tabs: z.array(z
    .object({
      index: z.number().int().min(0),
      title: z.string().max(512).optional(),
      url: z.string().max(4096).optional(),
      active: z.boolean().optional(),
    })
    .strict()).max(32),
  })
  .strict();

export const BrowserWebRTCOfferFrame = z
  .object({
    type: z.literal("browser_webrtc_offer"),
    agent_id: z.string().min(1).max(128),
    session_id: z.string().min(1).max(255),
    sdp: z.string().min(1).max(131072),
    capture_generation: z.number().int().min(1).max(9007199254740991).optional(),
    capture_id: z.string().min(1).max(128).optional(),
    offer_id: z.number().int().min(1).max(9007199254740991).optional(),
  })
  .strict();

export const BrowserWebRTCAnswerFrame = z
  .object({
    type: z.literal("browser_webrtc_answer"),
    session_id: z.string().max(255).optional(),
    sdp: z.string().min(1).max(131072),
    capture_generation: z.number().int().min(1).max(9007199254740991).optional(),
    capture_id: z.string().min(1).max(128).optional(),
    offer_id: z.number().int().min(1).max(9007199254740991).optional(),
  })
  .strict();

export const BrowserWebRTCStateFrame = z
  .object({
    type: z.literal("browser_webrtc_state"),
    session_id: z.string().max(255).optional(),
    available: z.boolean(),
    reason: z.enum(["disabled", "not_capable", "lite_build", "error", "multi_agent_capture_denied", "ingest_timeout", "offer_superseded"]).optional(),
    offer_id: z.number().int().min(1).max(9007199254740991).optional(),
    reason_detail: z.string().max(512).optional(),
    has_audio: z.boolean().optional(),
    active: z.boolean().optional(),
    ice_servers: z.array(z
    .object({
      urls: z.array(z.string().max(256)).max(4),
      username: z.string().max(256).optional(),
      credential: z.string().max(256).optional(),
    })
    .strict()).max(8).optional(),
  })
  .strict();

export const BrowserVideoHealthFrame = z
  .object({
    type: z.literal("browser_video_health"),
    session_id: z.string().max(255).optional(),
    state: z.enum(["transitioning", "lost", "recovering", "recovered", "unrecoverable"]),
    attempt: z.number().int().min(0).max(16).optional(),
    max_attempts: z.number().int().min(0).max(16).optional(),
    detail: z.string().max(512).optional(),
    capture_generation: z.number().int().min(1).max(9007199254740991).optional(),
    target_id: z.string().min(1).max(128).optional(),
    rtp_timestamp: z.number().int().min(0).max(4294967295).optional(),
    capture_id: z.string().min(1).max(128).optional(),
    css_width: z.number().int().min(1).max(16384).optional(),
    css_height: z.number().int().min(1).max(16384).optional(),
  })
  .strict();

export const BrowserCaptureHelloFrame = z
  .object({
    type: z.literal("browser_capture_hello"),
    token: z.string().min(16).max(256),
    ext_version: z.string().min(1).max(32),
  })
  .strict();

export const BrowserCaptureOfferFrame = z
  .object({
    type: z.literal("browser_capture_offer"),
    sdp: z.string().min(1).max(131072),
    capture_generation: z.number().int().min(1).max(9007199254740991).optional(),
    target_id: z.string().min(1).max(128).optional(),
    offer_id: z.number().int().min(1).max(9007199254740991).optional(),
  })
  .strict();

export const BrowserCaptureAnswerFrame = z
  .object({
    type: z.literal("browser_capture_answer"),
    sdp: z.string().min(1).max(131072),
    offer_id: z.number().int().min(1).max(9007199254740991).optional(),
    capture_generation: z.number().int().min(1).max(9007199254740991).optional(),
    target_id: z.string().min(1).max(128).optional(),
  })
  .strict();

export const BrowserCaptureControlFrame = z
  .object({
    type: z.literal("browser_capture_control"),
    action: z.enum(["recapture", "shutdown", "ping", "adapt_reset", "set_bitrate", "input_pressure"]),
    reason: z.string().max(512).optional(),
    max_bitrate: z.number().int().min(50000).max(40000000).optional(),
    expected_width: z.number().int().min(1).max(16384).optional(),
    expected_height: z.number().int().min(1).max(16384).optional(),
    capture_scale: z.number().min(1).max(4).optional(),
    capture_health: z
    .object({
      generation: z.number().int().min(0),
      track_state: z.enum(["live", "ended", "absent"]),
      track_muted: z.boolean(),
      peer_state: z.enum(["new", "connecting", "connected", "disconnected", "failed", "closed", "absent"]),
      source_frames: z.number().int().min(0).optional(),
      encoded_frames: z.number().int().min(0).optional(),
      packets_sent: z.number().int().min(0).optional(),
      sample_timestamp_ms: z.number().min(0).optional(),
    })
    .strict().optional(),
    capture_generation: z.number().int().min(1).max(9007199254740991).optional(),
    target_id: z.string().min(1).max(128).optional(),
  })
  .strict();

export const GoalStatusFrame = z
  .object({
    type: z.literal("goal_status"),
    session_id: z.string().min(1),
    goal_id: z.string().min(1).optional(),
    condition: z.string(),
    definition: z.string().optional(),
    round: z.number().int().min(0),
    max_rounds: z.number().int().min(1),
    latest_reason: z.string(),
    active_loops: z.number().int().min(0),
    cap: z.number().int().min(1),
    state: z.enum(["active", "waiting_on_user", "judge_unavailable", "re-planning", "judging", "done", "failed", "cleared", "judge_cas_loss", "blocked", "claim_overturned", "expired"]),
    criteria: z.array(z
    .object({
      id: z.string().optional(),
      kind: z.enum(["check", "prose", "behavior"]),
      judgment: z.enum(["boolean", "quantitative", "artifact"]),
      provenance: z.enum(["stated", "workspace", "floor", "inferred"]).optional(),
      text: z.string().min(1).max(1000),
      check: z
      .object({
        command: z.string().min(1),
        expected_exit_code: z.number().int().min(0).max(255),
      })
      .strict().optional(),
      behavior: z
      .object({
        tool: z.string().min(1),
        min_count: z.number().int().min(0).optional(),
        max_count: z.number().int().min(0).optional(),
        scope: z.enum(["attempt", "task_session"]).optional(),
      })
      .strict().optional(),
      author: z
      .object({
        kind: z.enum(["agent", "user"]),
        id: z.string().min(1),
      })
      .strict(),
      status: z.enum(["pending", "met", "unmet"]),
      clause_count: z.number().int().min(1).optional(),
    })
    .strict()).optional(),
    dod: z.array(z
    .object({
      id: z.string().optional(),
      kind: z.enum(["check", "prose", "behavior"]),
      judgment: z.enum(["boolean", "quantitative", "artifact"]),
      provenance: z.enum(["stated", "workspace", "floor", "inferred"]).optional(),
      text: z.string().min(1).max(1000),
      check: z
      .object({
        command: z.string().min(1),
        expected_exit_code: z.number().int().min(0).max(255),
      })
      .strict().optional(),
      behavior: z
      .object({
        tool: z.string().min(1),
        min_count: z.number().int().min(0).optional(),
        max_count: z.number().int().min(0).optional(),
        scope: z.enum(["attempt", "task_session"]).optional(),
      })
      .strict().optional(),
      author: z
      .object({
        kind: z.enum(["agent", "user"]),
        id: z.string().min(1),
      })
      .strict(),
      status: z.enum(["pending", "met", "unmet"]),
      clause_count: z.number().int().min(1).optional(),
    })
    .strict()).optional(),
    seq: z.number().int().min(1).optional(),
  })
  .strict();

export const LoopStatusFrame = z
  .object({
    type: z.literal("loop_status"),
    session_id: z.string().min(1),
    mode: z.enum(["interval", "self_paced"]),
    run: z.number().int().min(0),
    max_runs: z.number().int().min(1),
    next_delay: z.number().int().optional(),
    state: z.string(),
    seq: z.number().int().min(1).optional(),
  })
  .strict();

export const PlanStatusFrame = z
  .object({
    type: z.literal("plan_status"),
    plan_id: z.string(),
    state: z.enum(["draft", "approved", "running", "done", "failed"]),
    plan_phase: z.enum(["dispatching", "judging", "synthesizing", "idle", "awaiting_supervision", "stalled"]),
    progress: z.number().min(0).max(1),
    paused_reason: z.string().optional(),
  })
  .strict();

export const JudgeVerdictFrame = z
  .object({
    history_origin: HistoryEntryOrigin.optional(),
    type: z.literal("judge_verdict"),
    id: z.string(),
    scope: z.enum(["task", "plan", "goal"]),
    task_id: z.string().optional(),
    plan_id: z.string().optional(),
    round: z.number().int().min(1),
    met: z.boolean(),
    per_criterion: z.array(z
    .object({
      criterion_id: z.string().min(1),
      met: z.boolean(),
      reason: z.string(),
      evidence_quote: z.string().max(500).optional(),
      evidence_source: z.enum(["diff", "transcript", "machine_check", "file_read", "session_read"]).optional(),
      evidence_target: z.string().optional(),
      provenance: z.enum(["judge_read", "deterministic_check", "diff", "transcript", "session_read", "none"]).optional(),
      evidence: z.array(z
      .object({
        part: z.string().max(1000),
        source: z.string().optional(),
        target: z.string().optional(),
        quote: z.string().max(500),
      })
      .strict()).max(50).optional(),
    })
    .strict()),
    model: z.string(),
    judged_at: z.string(),
    judge_agent_id: z.string(),
    session_id: z.string().optional(),
    seq: z.number().int().min(1).optional(),
  })
  .strict();

export const BrowserHandoverNoticeFrame = z
  .object({
    history_origin: HistoryEntryOrigin.optional(),
    type: z.literal("browser_handover_notice"),
    session_id: z.string().min(1),
    message_id: z.string().min(1),
    text: z.string().max(2000),
  })
  .strict();

export const HelperEventFrameEvent = z
  .object({
    helper_session_id: z.string().min(1),
    helper_title: z.string().min(1).optional(),
    kind: z.enum(["verdict_unmet", "not_verified", "stopped", "restarted", "resume_refused", "timed_out", "finished", "question", "blocker", "failed"]),
    text: z.string().min(1),
    goal_id: z.string().min(1).optional(),
    created_at: z.string(),
  })
  .strict();

export const HelperEventFrame = z
  .object({
    history_origin: HistoryEntryOrigin.optional(),
    type: z.literal("helper_event"),
    session_id: z.string().min(1),
    message_id: z.string().min(1),
    helper_event: HelperEventFrameEvent,
    seq: z.number().int().min(1).optional(),
  })
  .strict();

export const GoalOutcomeFrameOutcome = z
  .object({
    goal_id: z.string().min(1),
    goal_text: z.string().min(1),
    ending: z.enum(["met", "rounds_exhausted", "stopped_by_user", "other"]),
    rounds_used: z.number().int().min(0),
    max_rounds: z.number().int().min(1),
    judge_reason: z.string().min(1).optional(),
    criteria_total: z.number().int().min(1).optional(),
    ended_at: z.string(),
  })
  .strict();

export const SystemLine = z
  .object({
    line_id: z.string().min(1).max(128),
    line_type: z.enum(["info", "warning", "error", "resolved", "needs_you"]),
    text: z.string().min(1).max(4096),
    min_level: z.enum(["normal", "verbose"]),
    created_at: z.string(),
  })
  .strict();

export const SystemLineFrameBase = z
  .object({
    type: z.literal("system_line"),
    session_id: z.string().min(1).max(255),
    seq: z.number().int().min(1).optional(),
    history_origin: HistoryEntryOrigin.optional(),
    line: SystemLine,
  })
  .strict();

export const SystemLineFrame = SystemLineFrameBase.refine((v) => (v["seq"] !== undefined) || (v["history_origin"] !== undefined), {
  message: "does not satisfy the schema's anyOf constraint",
});

export const GoalOutcomeFrame = z
  .object({
    history_origin: HistoryEntryOrigin.optional(),
    type: z.literal("goal_outcome"),
    session_id: z.string().min(1),
    message_id: z.string().min(1),
    outcome: GoalOutcomeFrameOutcome,
    seq: z.number().int().min(1).optional(),
  })
  .strict();

export const KnowledgeIndexProgressFrame = z
  .object({
    type: z.literal("knowledge_index_progress"),
    collection_id: z.string().min(1),
    workspace_id: z.string().min(1),
    phase: z.enum(["enumerating", "indexing", "idle", "failed"]),
    indexed_files: z.number().int().min(0),
    total_known: z.boolean(),
    total_files: z.number().int().min(0).optional(),
    skipped_files: z.number().int().min(0).optional(),
    error: z.string().optional(),
    updated_at: z.string().optional(),
  })
  .strict();

export const ErrorPayload = z
  .object({
    llm_error: LLMError,
  })
  .strict();

export const ReplayErrorPayload = z
  .object({
    llm_error: LLMErrorReplay,
  })
  .strict();

export const BrowserInputOfferFrame = z
  .object({
    type: z.literal("browser_input_offer"),
    session_id: z.string().min(1).max(255),
    input_epoch: z.number().int().min(1).max(9007199254740991),
    control_epoch: z.number().int().min(0).max(9007199254740991),
    offer_id: z.number().int().min(1).max(9007199254740991),
    agent_id: z.string().min(1).max(128),
    sdp: z.string().min(1).max(131072),
  })
  .strict();

export const BrowserInputAnswerFrame = z
  .object({
    type: z.literal("browser_input_answer"),
    session_id: z.string().min(1).max(255),
    input_epoch: z.number().int().min(1).max(9007199254740991),
    control_epoch: z.number().int().min(0).max(9007199254740991),
    offer_id: z.number().int().min(1).max(9007199254740991),
    sdp: z.string().min(1).max(131072),
  })
  .strict();

export const BrowserInputStateFrame = z
  .object({
    type: z.literal("browser_input_state"),
    session_id: z.string().min(1).max(255),
    input_epoch: z.number().int().min(1).max(9007199254740991),
    control_epoch: z.number().int().min(0).max(9007199254740991),
    offer_id: z.number().int().min(1).max(9007199254740991),
    state: z.enum(["connecting", "ready", "failed", "closed"]),
    reason: z.string().max(512).optional(),
  })
  .strict();

export const BrowserInputFinishedFrame = z
  .object({
    type: z.literal("browser_input_finished"),
    input_epoch: z.number().int().min(1).max(9007199254740991),
    control_epoch: z.number().int().min(0).max(9007199254740991),
    finished_through_seq: z.number().int().min(1).max(9007199254740991),
  })
  .strict();

export const BrowserInputDroppedFrame = z
  .object({
    type: z.literal("browser_input_dropped"),
    input_epoch: z.number().int().min(1).max(9007199254740991),
    control_epoch: z.number().int().min(0).max(9007199254740991),
    through_seq: z.number().int().min(1).max(9007199254740991),
    lost_unstarted: z.boolean(),
  })
  .strict();

export const BrowserInputControlAckFrame = z
  .object({
    type: z.literal("browser_input_control_ack"),
    session_id: z.string().min(1).max(255),
    input_epoch: z.number().int().min(0).max(9007199254740991),
    control_epoch: z.number().int().min(0).max(9007199254740991),
    ok: z.boolean(),
    reason: z.string().max(512).optional(),
    capture_id: z.string().min(1).max(128).optional(),
    capture_generation: z.number().int().min(1).max(9007199254740991).optional(),
  })
  .strict();

export const SessionHistoryContext = z
  .object({
    spans: z.array(z
    .object({
      span_id: z.string().min(1),
      start: SubagentStartFrame.optional(),
      state: SubagentStateFrame.optional(),
      message: SubagentMessageFrame.optional(),
      end: SubagentEndFrame.optional(),
      has_run: z.boolean().optional(),
    })
    .strict()),
    duplicate_ids: z.array(z
    .object({
      kind: z.enum(["message", "tool"]),
      id: z.string().min(1),
      canonical_position: z.string().min(47).max(47).regex(/^hp1_[A-Za-z0-9_-]{43}$/),
      occurrence_count: z.number().int().min(2),
    })
    .strict()),
  })
  .strict();

export const SessionHistoryPageInfo = z
  .object({
    mode: z.enum(["latest", "older", "newer", "window_refresh"]),
    limit: z.number().int().min(20).max(100),
    min_rows: z.number().int().min(1).max(100),
    row_count: z.number().int().min(0),
    source_group_count: z.number().int().min(0).max(100),
    soft_byte_budget: z.number().int().min(1),
    byte_ceiling: z.number().int().min(1),
    projected_bytes: z.number().int().min(0),
    byte_budget_exceeded: z.boolean(),
    stop_reason: z.enum(["row_target", "source_cap", "clear", "end", "range_end", "byte_budget", "byte_ceiling"]),
    budget_override: z.enum(["height_floor", "atomic_group"]).optional(),
    first_position: z.string().min(47).max(47).regex(/^hp1_[A-Za-z0-9_-]{43}$/).optional(),
    last_position: z.string().min(47).max(47).regex(/^hp1_[A-Za-z0-9_-]{43}$/).optional(),
    stopped_at_clear: z.boolean().optional(),
    latest_clear: z
    .object({
      entry_id: z.string().min(1),
      history_position: z.string().min(47).max(47).regex(/^hp1_[A-Za-z0-9_-]{43}$/),
    })
    .strict().optional(),
    retention_generation: z.string().min(1),
    context: SessionHistoryContext,
  })
  .strict();

export const SessionSnapshotFrame = z
  .object({
    type: z.literal("session_snapshot"),
    session_id: z.string().min(1).max(255),
    seq: z.number().int().min(1),
    boot_id: z.string().optional(),
    has_earlier: z.boolean(),
    has_later: z.boolean(),
    next_before: z.string().min(47).max(47).regex(/^hp1_[A-Za-z0-9_-]{43}$/).optional(),
    next_after: z.string().min(47).max(47).regex(/^hp1_[A-Za-z0-9_-]{43}$/).optional(),
    page_info: SessionHistoryPageInfo,
    reason: z.enum(["cursor_ahead", "retention_exceeded", "unknown_position", "boot_mismatch"]).optional(),
    secret_requests: z.array(SessionStateSecretRequest).max(1000).optional(),
  })
  .strict();

export const CatchUpCompleteFrame = z
  .object({
    type: z.literal("catch_up_complete"),
    session_id: z.string().min(1).max(255),
    seq: z.number().int().min(1),
    boot_id: z.string().optional(),
    mode: z.enum(["incremental", "snapshot", "live_only"]),
  })
  .strict();

export const UserMessageFrame = z
  .object({
    room_ref: RoomRef.optional(),
    type: z.literal("user_message"),
    session_id: z.string().min(1).max(255),
    id: z.string().min(1),
    client_message_id: z.string().min(1).max(128).optional(),
    content: z.string().max(5242880),
    attachments: z.array(z
    .object({
      type: z.enum(["image", "audio", "video", "file"]),
      path: z.string(),
      size: z.number().int(),
      mime_type: z.string(),
    })
    .strict()).optional(),
    timestamp: z.string(),
    agent_id: z.string().optional(),
    participant: ChatParticipant.optional(),
    seq: z.number().int().min(1).optional(),
  })
  .strict();

export const AgentCreatedFrame = z
  .object({
    type: z.literal("agent_created"),
    agent_id: z.string().min(1).max(128),
  })
  .strict();

export const MailPanelObserverFrame = z
  .object({
    type: z.literal("mail_panel_observer"),
    action: z.enum(["open", "close"]),
    observer_id: z.string().min(1),
    workspace_id: z.string().min(1),
  })
  .strict();

export const MailPanelObserverAckFrame = z
  .object({
    type: z.literal("mail_panel_observer_ack"),
    action: z.enum(["open", "close"]),
    observer_id: z.string().min(1),
    workspace_id: z.string().min(1),
  })
  .strict();

export const MailPanelObserverErrorFrame = z
  .object({
    type: z.literal("mail_panel_observer_error"),
    observer_id: z.string().min(1).optional(),
    workspace_id: z.string().min(1).optional(),
    code: z.enum(["unauthorized_workspace", "malformed_frame"]),
    error: z.string(),
  })
  .strict();

// ── WS frame discriminated union ─────────────────────────────────────────────

export const WsFrame = z.discriminatedUnion("type", [
  SecretRequestFrame,
  SecretRequestResolvedFrame,
  RoomEntryFrame,
  RoomMemberStateFrame,
  AttachRoomFrame,
  RoomSnapshotFrame,
  RoomMetaFrame,
  AuthFrame,
  MessageFrameBase,
  CancelFrame,
  RedirectFrame,
  PingFrame,
  PongFrame,
  ChatPresenceFrame,
  AttachSessionFrame,
  DevicePairingResponseFrame,
  SessionStartedFrame,
  MessageStatusFrame,
  TokenFrame,
  DoneFrame,
  ErrorFrame,
  ToolCallStartFrame,
  ToolCallResultFrame,
  SubagentStartFrame,
  SubagentEndFrame,
  SubagentMessageFrame,
  SubagentStateFrame,
  TaskStatusChangedFrame,
  TaskRunStatusFrame,
  ReplayMessageFrame,
  ReplayErrorFrame,
  ToolResultProjectionFrame,
  RateLimitFrame,
  ProviderRetryFrameBase,
  ProviderStatusFrameBase,
  ContextWindowNoticeFrame,
  ProviderFallbackFrame,
  ProviderFallbackNote,
  LibraryChangedFrame,
  MediaFrame,
  OpenInLibraryFrame,
  ToolApprovalRequiredFrame,
  ToolApprovalResolvedFrame,
  AskUserQuestionFrame,
  AskUserAnswerFrame,
  TurnStartedFrame,
  SessionStateFrame,
  SystemOverloadFrame,
  ReplayWarningFrame,
  CancelStageFrame,
  CancelIdleFrame,
  SendRefusedFrame,
  ServerCapabilitiesFrame,
  CommandReceivedFrame,
  SessionModeUpdateFrame,
  SessionModeUpdatedFrame,
  DevicePairingRequestFrame,
  WhatsAppPairingFrame,
  WhatsAppPairingSubscribeFrame,
  NotificationCreatedFrame,
  NotificationChangedFrame,
  NotificationDeletedFrame,
  NotificationClearedFrame,
  BrowserAttachFrame,
  BrowserInputFrame,
  BrowserControlFrame,
  BrowserDetachFrame,
  BrowserStatusFrame,
  BrowserViewportFrame,
  BrowserTabActionFrame,
  BrowserTabsFrame,
  BrowserWebRTCOfferFrame,
  BrowserWebRTCAnswerFrame,
  BrowserWebRTCStateFrame,
  BrowserVideoHealthFrame,
  BrowserCaptureHelloFrame,
  BrowserCaptureOfferFrame,
  BrowserCaptureAnswerFrame,
  BrowserCaptureControlFrame,
  GoalStatusFrame,
  LoopStatusFrame,
  PlanStatusFrame,
  JudgeVerdictFrame,
  BrowserHandoverNoticeFrame,
  HelperEventFrame,
  SystemLineFrameBase,
  GoalOutcomeFrame,
  KnowledgeIndexProgressFrame,
  BrowserInputOfferFrame,
  BrowserInputAnswerFrame,
  BrowserInputStateFrame,
  BrowserInputFinishedFrame,
  BrowserInputDroppedFrame,
  BrowserInputControlAckFrame,
  SessionSnapshotFrame,
  CatchUpCompleteFrame,
  UserMessageFrame,
  AgentCreatedFrame,
  MailPanelObserverFrame,
  MailPanelObserverAckFrame,
  MailPanelObserverErrorFrame,
]).superRefine((v, ctx) => {
  const refined = ({
    "message": MessageFrame,
    "provider_retry": ProviderRetryFrame,
    "provider_status": ProviderStatusFrame,
    "system_line": SystemLineFrame,
  } as Record<string, z.ZodTypeAny>)[v.type];
  if (!refined) return;
  const result = refined.safeParse(v);
  if (!result.success) for (const issue of result.error.issues) ctx.addIssue(issue);
});

export type WsFrameType = z.infer<typeof WsFrameType>;
export type WsFrame = z.infer<typeof WsFrame>;

/**
 * This file was auto-generated from contracts/asyncapi.yaml.
 * Do not make direct changes to the file.
 * Re-run: node scripts/_gen-asyncapi-types.mjs
 *
 * Self-contained AsyncAPI (WebSocket frame) Zod runtime schemas — safe to
 * import directly. Unlike src/lib/api/generated/schemas.ts (REST + WS,
 * concatenated), importing from here does NOT pull in the REST Zodios
 * `makeApi([...])` call, which references every REST schema and defeats
 * tree-shaking. WS-frame runtime validation (src/lib/ws.ts,
 * src/workers/ws-parser.worker.ts, src/lib/browserLiveWs.ts, and any other
 * SPA code that validates a live WS frame at runtime) MUST import from
 * here, not from schemas.ts.
 */

import { z } from "zod";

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
    started_at: z.string().optional(),
    activity_description: z.string().min(1).max(80).regex(/^[^\r\n\x85]+$/).optional(),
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
    started_at: z.string().optional(),
    activity_description: z.string().min(1).max(80).regex(/^[^\r\n\x85]+$/).optional(),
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
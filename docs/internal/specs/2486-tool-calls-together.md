# #2486 — Tool calls sent together run together

Status: Approved

Baseline: `dbec1bfaf00899cda2df5d41e3399e7003d2d88f`. **V** = verified by reading this release, not tested. **I** = inferred or specified for v1.

- Epic #2486; neighbours #2487 (chat saving) and #2305 (approvals). No rider is specified.
- Decision record: the architect approved the seven decisions below with the v1 scope described here. No new ADR.
- Security and user promises: a connected server's hint is its own statement, not a permission grant. Auto and approvals still decide per call in reply order (`pkg/agent/loop_run_turn_tools.go::resolveAskPolicy`, `requestAskApproval`, V). Keep the Stop behavior from `pkg/agent/turn_exit.go::requestGracefulInterrupt`, `requestHardAbort` (V).
- Accessibility and design system: no new screen element, action or keyboard behavior.

## Goal and scope

An agent can send independent calls in one model answer. Their work can overlap; the agent and the person get the results in the order sent. A person can still stop the work, answer a question, or change direction. The tool starts after its start write is attempted. Before #2487 that write still waits for disk confirmation (`pkg/agent/started_tool_outcome.go::writeStartedReceipt`, V); with #2487 it writes first and leaves confirmation to the background. #2486 alone does not remove that wait.

This applies to native chats and helpers, not external workers' tool engines. Permissions, contracts and Stop behavior stay the same. No setting, queue, lock service, dependency graph or new worker cap; existing limits remain.

| Requirement | Story and acceptance criterion |
|---|---|
| R1 | **S1.1 (P0, agent):** Given one answer with independent calls, when they run, then eligible bodies overlap and start, save, display and model-result order are stable. An ordered call drains its predecessors and runs alone. |
| R2 | **S1.2 (P0, agent):** Given same-target calls or two helpers editing one file, when both write, then no successful change is silently lost; calls in one answer respect reply order. An explicit overwrite still replaces content. |
| R3 | **S2.1 (P0, person):** Given running tools, when Stop, steering, a park or an error intervenes, then the exit rules below apply and there is no duplicate or late result. |
| R4 | **S2.2 (P0, person):** Given a question, refusal, revoked grant or budget boundary, when admission reaches it, then earlier required outcomes are known and no forbidden or unapproved body runs. |
| R5 | **S2.3 (P1, person):** Given two running calls, when the chat is open, reloaded or attached in another tab, then it shows both under the same reply, in order, and settles each by its own ID. |
| R6 | **S2.4 (P1, person and agent):** Written ends precede live/model results and successful completion. With #2487, results can reach the model and live chat before disk confirmation; Stop and turn completion wait for confirmation unless saving fails. Save errors are visible. |
| R7 | **S1.3 (P1, agent):** Given the working scheduler, when new guidance is present, then it tells the agent to send independent calls together and use `run_in_background` for long commands. |

## Execution and impact

V: `pkg/agent/loop_run_turn_iterations.go::dispatchToolCalls` records the answer; `pkg/agent/loop_run_turn_tools.go::executeToolCalls` runs one complete call at a time. I: high impact on native chats, helpers, Stop and recovery. Keep the synchronous registry wrapper for callers such as `pkg/agent/loop_pre_approval.go::executeOrPreRefused` (V).

**Prepare — turn, reply order.**

- Use a fresh frame, cancellable context and owned arguments per call. Keep round state, including successful `set_goal`, on the turn.
- Preserve the order in `pkg/agent/loop_run_turn_tools.go::executeToolCalls` (V): validation, quarantine, hooks, policy, grants, approval and dispatch checks. Recheck policy, connector assignment and approved arguments at dispatch. Classify the final tool and approved arguments.
- Move registry lookup, refusal, argument recording/redaction, start logging, dependency capture, `prepareArguments` and `WithToolContext` into preparation (`pkg/tools/registry.go::ToolRegistry.ExecuteWithContext`, V). Execute the real inputs, not the redacted copy.
- Reserve and announce the start; attempt to write it before body entry. Apply the save-failure rule below.

**Body — eligible synchronous work only.**

- Workers get no `ex`, `rx`, `rt`, `ts`, message slice, or turn-writing callback. Snapshot reloadable dependencies; lookup does not protect later `SetMediaStore`, `SetAuditLogger` or `SetMemoryRateLimiter` (V: `pkg/tools/registry.go`).
- Keep Stop-aware external admission (`pkg/agent/loop_run_turn_tools.go::guardAndDispatch`, V). Do not bypass family wrappers or put async callbacks on workers.
- Catch panics in the invoking goroutine, serial or parallel. Keep the nil-result failure and `invoked` flag. Send one owned result and typed finish data to the slot's private buffer; copy shared slices. No worker publishes to chat or the model.

**Settle — turn, reply order.**

- Apply that slot's finish effects, registry normalization and final audit. Keep goal/refusal handling, `AfterTool`, loop bookkeeping, result filtering, window fit and receipt work in the order of `guardAndDispatch`, `recordToolResult`, `persistToolResult` and `finishCall` (V: `pkg/agent/loop_run_turn_tools.go`; registry finish: `pkg/tools/registry.go::ToolRegistry.ExecuteWithContext`).
- Route all tool writes through one small turn-owned saver. It preserves the order of starts and the order of settlements; no worker writes to chat storage.
- Separate media preparation from delivery: `deliverToolOutput` can send before `persistToolResult` (V: same file). Publish successful ends and media after their ordered writes return, without a separate disk wait.

**Barriers and admission.**

- Use fixed reply slots, not a queue. An ordered, interactive or conflicting position waits for prior settlement, runs alone, and settles before later admission.
- If a normalized answer has an empty or repeated call ID, route the **whole answer** through the serial path. Do not repair IDs or add a refusal. V: `pkg/providers/common/common.go::ParseResponse` and `pkg/providers/openai_compat/provider.go::assembleStreamToolCalls` pass IDs through; `pkg/providers/toolcall_utils.go::NormalizeToolCall` and `pkg/agent/loop_run_turn_response.go::agentLoopRunTurnResponse.recordToolCalls` do not make them unique. Keep the legacy display/receipt behavior for this fallback.
- Drain before a hook that does I/O, takes locks or needs earlier results unless its contract proves independence. Do not launch a later side effect across a preceding hook that can stop it.
- Check the Stop/steering fence before each reservation, at body entry, while waiting for the oldest slot and after settlement. Use `pkg/agent/cancel_stop.go::admitUnlessStopped` (V) as the admission boundary; hold no fence lock across body work or saves.
- Check permissions, approvals and turn-owned quotas in reply order before body entry. Quota checks at the start of a tool’s own `Execute` stay there and are not barriers; a refusal is that call’s result. Charge once.
- Drain for verifier counts and bytes (`pkg/agent/verifier_budget.go::VerifierBudget.CheckCap`, `RecordToolCall`; `pkg/agent/tool_result_admit.go::AgentLoop.admitToolResult`, V). Drain an identical pending signature and a pending suffix that could reach the loop threshold. Use settled mediated results for the breaker; keep round-level repeat Stop at the round boundary (`pkg/agent/tool_failure_circuit_breaker.go::detectOscillationAhead`, `recordToolCallOutcomeForLoopDetection`; `pkg/agent/loop_run_turn_tools.go::finishToolIteration`, V).

**What the person sees.** The earlier call runs first. The card for the exact question opens after its predecessors settle; its waiting time starts when it opens. Later calls do not start while it waits. There is no queued marker and no contract change. The release already opens and starts the approval wait at `pkg/agent/loop_run_turn_tools.go::requestAskApproval`; `pkg/tools/ask_user_question.go::AskUserQuestionTool.Execute` opens a clarification at execution (V). Keep denial, timeout and Stop on those paths, including `pkg/agent/stop_waiting_calls.go::skipAfterStop` (V).

## Built-in decisions

One production table (`pkg/tools/tool_execution_order.go`, proposed), keyed by exact registered name. **T** = together with every call that no rule below keeps in order, subject to admission above; **K** = together for independent known targets; **O** = in order. A tool is eligible only if it needs no tool-specific change or was explicitly named for v1. Unlisted or replaced-by-unknown tools are O. The rules below are not permission data.

V: `pkg/gateway/central_builtin_registry.go::buildCentralBuiltinRegistry` supplies the catalog; `pkg/agent/instance.go::NewAgentInstance` and `pkg/agent/email_tools.go::registerEmailToolsForAgent` include live grep and conditional mail. B11 checks both the catalog and representative live registrations, not just policy names. `connect_mailbox`, `read_conversation` and `list_mailboxes` are policy names only (`pkg/gateway/gateway_sandbox.go::buildKnownBuiltinToolNames`, compared with live registration, V).

| Tool | v1 | Release evidence (V) and v1 rule where needed (I) |
|---|---|---|
| `search_web` | T | `pkg/tools/web_search.go::executeDynamic` — per-request options/results |
| `fetch_url` | T | `pkg/tools/web_fetch.go::doFetch` — per-request fetch/decoding |
| `grep` | T | `pkg/tools/grep.go::GrepTool.Execute` — local search |
| `read_file` | T | `pkg/tools/filesystem.go::ReadFileTool.readOpenFile`, `extractDocument` — local buffers; extraction may reread |
| `list_directory` | T | `pkg/tools/filesystem.go::ListDirTool.Execute` — local listing |
| `library_list` | T | `pkg/tools/library_tool.go::LibraryListTool.Execute` — scoped directory reader |
| `library_read` | T | `pkg/tools/library_tool.go::LibraryReadTool.Execute` — scoped file reader |
| `list_mounts` | T | `pkg/tools/list_mounts.go::ListMountsTool.Execute` — reads mounts |
| `list_agents` | T | `pkg/tools/task_query.go::AgentListTool.Execute` — local projection |
| `get_agent` | T | `pkg/sysagent/tools/agent_get.go::AgentGetTool.Execute` — read/project details |
| `list_tasks` | T | `pkg/task/store.go::Store.List` — returned rows for local sort |
| `get_task` | T | `pkg/tools/read_tools.go::TaskGetTool.Execute` — task/goal readback |
| `get_plan` | T | `pkg/tools/read_tools.go::PlanGetTool.Execute` — plan/member readback |
| `get_goal` | T | `pkg/agent/goal_record_wiring.go::activeGoalForSession` — reads current goal |
| `list_jobs` | T | `pkg/tools/list_jobs.go::ListJobsTool.Execute` — local roster |
| `list_workspaces` | T | `pkg/sysagent/tools/workspace.go::WorkspaceListTool.Execute` — local list/counts |
| `get_workspace` | T | `pkg/sysagent/tools/workspace.go::WorkspaceGetTool.Execute` — local details/counts |
| `get_config` | T | `pkg/sysagent/tools/config.go::ConfigGetTool.Execute` — redacted readback |
| `get_usage` | T | `pkg/sysagent/tools/diag.go::UsageQueryTool.Execute`; `pkg/session/unified_list.go::UnifiedStore.listSessionsFiltered` — per-call totals from guarded reads |
| `list_providers` | T | `pkg/sysagent/tools/provider.go::ProviderListTool.Execute` — configuration and credential presence |
| `list_channels` | T | `pkg/sysagent/tools/channel.go::ChannelListTool.Execute` — local projection |
| `list_mcp_servers` | T | `pkg/sysagent/tools/mcp.go::MCPListTool.Execute` — config/status snapshot |
| `find_skills` | T | `pkg/tools/skills_search.go::FindSkillsTool.Execute`; `pkg/skills/search_cache.go::SearchCache.Get`, `Put` — shared exact/similar cache, independent registry requests |
| `knowledge_list` | T | `pkg/knowledge/knowledge_list.go::ListTool.Execute` — quota plus inventory |
| `knowledge_describe` | T | `pkg/knowledge/tools.go::DescribeTool.openPropertyIndex`; `pkg/vaultprops/reader.go::Open` — read-only open of existing index; missing/unusable is refused, not repaired |
| `knowledge_find` | T | `pkg/vaultprops/find_tool.go::openFindStore`; `pkg/vaultprops/find_env.go::OpenFindEnv` — cold reconciliation can write |
| `knowledge_read` | T | `pkg/knowledge/tools.go::ReadTool.Execute`, `gather` — note/version read and quota |
| `read_inbox` | T | `pkg/tools/email.go::ReadInboxTool.Execute`; `pkg/email/pool.go::Client.withMailSession` — bounded observational read |
| `search_email` | T | `pkg/email/transport.go::Client.Search` — shared account read budget |
| `list_email_attachments` | T | `pkg/email/attachment_parts.go::Client.ReadMessageMeta` — reads flags as well as metadata |
| `read_email_attachment` | T | `pkg/email/attachment_parts.go::Client.ReadAttachmentPart` — part fetch without save |
| `inspect_session` | T | `pkg/tools/inspect_session.go::InspectSessionTool.Execute` — scoped transcript view |
| `recall_memory` | T | `pkg/agent/memory.go::MemoryStore.SearchEntriesInScope`; `pkg/agent/memory_citation.go::citationTracker.RecordRecalled` — protected index and citation marks |
| `remember` | T | `pkg/tools/memory.go::RememberTool.Execute`; `pkg/agent/memory.go::MemoryStore.AppendLongTermToScope` — room writes and dedup |
| `create_image` | T | `pkg/tools/create_image.go::CreateImageTool.Execute`, `finish`, `readStartingPictures`; `pkg/tools/resolvepath.go::createNumbered` — overlap provider work; settle names, usage and media in reply order. |
| `run_doctor` | T | `pkg/sysagent/tools/diag.go::DoctorRunTool.Execute` — diagnostics, not repair |
| `write_file` | K | `pkg/tools/filesystem.go::WriteFileTool.Execute`; `pkg/tools/resolvepath.go::PathHandle.WriteFile` — replacement atomic but previous checks are not |
| `edit_file` | K | `pkg/tools/edit.go::editFile` — read, replace, write |
| `append_file` | K | `pkg/tools/edit.go::appendFile` — reads old bytes and replaces |
| `knowledge_edit` | K / O | `pkg/knowledge/knowledge_edit.go::EditTool.Execute`; `pkg/knowledge/author.go::EditNote`, `refreshIndexesForNote` — note/version lock, derived index refresh. K only for `append_section` and `replace_body` on different notes; O otherwise. Keep the existing note/version lock. |
| Connected server tool | T / O | T only for explicit `readOnlyHint: true`; otherwise O. `pkg/mcp/manager.go::Manager.CallTool` releases its lock before the request. `pkg/tools/mcp_tool.go::MCPTool.AutoApproveVerdict` also accepts `destructiveHint: false`, which is not an overlap hint. Each request uses a child of the turn’s call context, so Stop cancels it. Media storage can stay in the body (`pkg/media/store.go::FileMediaStore.Store`, `storeRef`, V: unique refs and locked updates); only delivery is ordered. A size-limit or terminal connection failure can affect siblings (`pkg/mcp/ingest_bound.go::ingestGuard.trip`, V); each affected call fails once. |

### Later, with what it takes

The tools and modes below stay O in v1. Evidence is from the release (V); revisiting them is not work for #2486.

- `preview_document` — `pkg/tools/preview_document.go::PreviewDocumentTool.Execute`; `pkg/tools/preview_document_result.go::PreviewDocumentTool.storeThumbnail` — render, run audit and media; separate rendering from run audit and media publication.
- `list_secrets` — `pkg/tools/list_secrets.go::ListSecretsTool.Execute`; `pkg/agent/secret_request_wire.go::AgentLoop.secretCredentialStore` — guarded inventory; binding can initialize the store; separate inventory from lazy credential-store binding.
- `list_skills` — `pkg/sysagent/tools/skill.go::observeListRow` — records/clears edit revisions; separate the listing from edit-revision observations.
- `get_skill` — `pkg/sysagent/tools/skill_read.go::GetSkillTool.Execute`, `observeFailure` — same mark on read/error; separate the read from edit-revision observations.
- `list_models` — `pkg/providers/image_models.go::ImageModels.loadOpenRouter`, `CanChange` — shared last catalogue; separate provider lookup from shared catalogue changes.
- `read_message` — `pkg/email/transport.go::Client.ReadMessage`, `fetchMessages`; `pkg/email/agent_read.go::Client.markAgentRead` — PEEK reads without marking, then explicit STORE; separate fetch from the observed read-state change.
- `recall_conversation` — `pkg/agent/recall_conversation.go::recallConversationToolExecute.buildAndStoreSpan`, `RecallConversationTool.executeToolCallID` — normal recall and `tool_call_id` paging both install a span; separate retrieval from installation of the turn’s recall span.
- `run_retrospective` — `pkg/tools/memory.go::RetrospectiveTool.Execute`; `pkg/agent/memory.go::MemoryStore.AppendRetro` — same session/day append; preserve same-file append order.
- `delegate` — `pkg/tools/delegate_run.go::delegateToolExecuteRun.launchAndDispatch`; `pkg/agent/steer_launcher.go::SteerLauncher.Dispatch` — child admission and launch result; keep launch and control ordered; child turns still overlap.
- `ToolSearch` — `pkg/tools/tools_tool.go::ToolsTool.execSearchAndLoad`, `execLoad`; `pkg/tools/registry.go::ToolRegistry.SnapshotSearchableToolsOn`, `PromoteTools` — promotion changes TTL, not the ranking corpus; separate query ranking from tool loading and promotion.
- `Skill` — `pkg/tools/skill.go::SkillTool.execSearch`, `execLoad`; `pkg/agent/skill_activation.go::AgentLoop.loadSkillActivation` — search vs activation marks; separate search from activation and edit-revision effects.
- `browser_get_text` — `pkg/tools/browser/tool_get_text.go::GetTextTool.Execute`; `pkg/tools/browser/frames.go::startTabCall` — page read after scope/input work; separate the read from tab setup and input handling.
- `browser_snapshot` — `pkg/tools/browser/tools_snapshot.go::SnapshotTool.Execute` — call-local outline after tab setup; separate the snapshot from tab setup and input handling.
- `browser_list_tabs` — `pkg/tools/browser/tabs.go::ListTabsTool.Execute`; `pkg/tools/browser/manager_tabs.go::BrowserManager.ListTabsState` — locked inventory; prove the locked inventory can be returned without the browser barrier.
- `browser_screenshot` — `pkg/tools/browser/tool_screenshot.go::ScreenshotTool.Execute`, `AutoApproveVerdict`, `screenshotFilename`; `pkg/tools/browser/page_picture.go::saveInWorkFolder` — timestamp name, capture and save; separate capture from actions and recording; keep output paths unique and approved.
- `download_email_attachment` — `pkg/tools/email_attachments.go::DownloadEmailAttachmentTool.Execute`; `pkg/mailattachment/service.go::Service.Save` — capped fetch before filename allocation; separate fetch from ordered name allocation and save.
- `knowledge_edit` modes `create`, `set_property`, `link`, `embed`, `relation` — keep ordered; prove independence of their effects before revisiting.
- `knowledge_base_create` — `pkg/knowledge/knowledge_base_create.go::CreateBaseTool.Execute`; `pkg/knowledge/detect.go::CreateInWorkspace` — ancestor check and initialization; prove independent roots across ancestor checks and initialization.
- `AskUserQuestion` — `pkg/tools/ask_user_question.go::AskUserQuestionTool.Execute` — pending question/park; keep the turn barrier.
- `set_goal` — `pkg/tools/set_goal.go::SetGoalTool.Execute` — new goal affects later calls; keep the turn barrier.
- `goal_claim` — `pkg/tools/goal_claim.go::GoalClaimTool.Execute` — claim/verification; keep the turn barrier.
- `set_todos` — `pkg/tools/todos.go::SetTodosTool.Execute` — replaces checklist; keep the turn barrier.
- `request_mount` — `pkg/tools/request_mount.go::RequestMountTool.Execute` — user permission; keep the turn barrier.
- `request_secret` — `pkg/tools/request_secret.go::RequestSecretTool.Execute` — user secret card; keep the turn barrier.
- `browser_handover` — `pkg/tools/browser/tools_handover.go::HandoverTool.Execute` — gives control to person; prove tab and control isolation.
- `browser_login` — `pkg/tools/browser/tools_login.go::LoginTool.Execute` — sign-in and human handoff; prove tab and control isolation.
- `browser_navigate` — `pkg/tools/browser/tool_navigate.go::NavigateTool.Execute` — changes page; prove tab and control isolation.
- `browser_open_tab` — `pkg/tools/browser/tabs.go::OpenTabTool.Execute` — changes tab set; prove tab and control isolation.
- `browser_click` — `pkg/tools/browser/tool_click.go::ClickTool.Execute` — page action; prove tab and control isolation.
- `browser_type` — `pkg/tools/browser/tool_type.go::TypeTool.Execute` — changes input; prove tab and control isolation.
- `browser_select_option` — `pkg/tools/browser/tool_select.go::SelectOptionTool.Execute` — changes selection; prove tab and control isolation.
- `browser_press_key` — `pkg/tools/browser/tool_press_key.go::PressKeyTool.Execute` — sends input; prove tab and control isolation.
- `browser_hover` — `pkg/tools/browser/tool_hover.go::HoverTool.Execute` — changes page state; prove tab and control isolation.
- `browser_handle_dialog` — `pkg/tools/browser/tools_dialog.go::HandleDialogTool.Execute` — answers dialog; prove tab and control isolation.
- `browser_wait` — `pkg/tools/browser/tool_wait.go::WaitTool.Execute` — waits for page state; prove tab and control isolation.
- `browser_evaluate` — `pkg/tools/browser/tool_evaluate.go::EvaluateTool.Execute` — script effects not known; prove tab and control isolation.
- `browser_upload_file` — `pkg/tools/browser/tool_upload.go::UploadFileTool.Execute` — sends input/file; prove tab and control isolation.
- `browser_steps` — `pkg/tools/browser/tools_steps.go::StepsTool.Execute`; `pkg/agent/browser_steps.go::stepRunner.RunStep` — ordered nested dispatch; preserve nested dispatch and the outer receipt; keep the barrier.
- `browser_switch_tab` — `pkg/tools/browser/tabs.go::SwitchTabTool.Execute` — changes current tab; prove tab and control isolation.
- `browser_close_tab` — `pkg/tools/browser/tabs.go::CloseTabTool.Execute` — removes tab; prove tab and control isolation.
- `bash` — `pkg/tools/shell.go::ExecTool.Execute`, `ExecuteAsync` — arbitrary effects; keep commands ordered and use background jobs for overlap.
- `environment_setup` — `pkg/tools/environment_setup.go::EnvironmentSetupTool.ExecuteAsync` — installation/job launch; prove distinct targets and side effects before allowing overlap.
- `install_skill` — `pkg/tools/skills_install.go::InstallSkillTool.Execute` — modifies installed skills; prove distinct targets and side effects before allowing overlap.
- `serve_web` — `pkg/tools/web_serve.go::WebServeTool.Execute` — server/directory/port; prove distinct targets and side effects before allowing overlap.
- `set_config` — `pkg/sysagent/tools/config.go::ConfigSetTool.Execute` — config write; guard readers from stale state.
- `configure_provider` — `pkg/sysagent/tools/provider.go::ProviderConfigureTool.Execute` — provider changes; guard readers from stale state.
- `connect_channel` — `pkg/sysagent/tools/channel_connect.go::ChannelConnectTool.Execute` — channel bootstrap; guard readers from stale state.
- `configure_channel` — `pkg/sysagent/tools/channel.go::ChannelConfigureTool.Execute` — channel config write; guard readers from stale state.
- `enable_channel` — `pkg/sysagent/tools/channel.go::ChannelEnableTool.Execute` — channel lifecycle; guard readers from stale state.
- `disable_channel` — `pkg/sysagent/tools/channel.go::ChannelDisableTool.Execute` — channel lifecycle; guard readers from stale state.
- `set_channel_outbound` — `pkg/sysagent/tools/channel_outbound.go::ChannelOutboundTool.Execute` — recipient policy; guard readers from stale state.
- `add_mcp_server` — `pkg/sysagent/tools/mcp.go::MCPAddTool.Execute` — server configuration; guard readers from stale state.
- `remove_mcp_server` — `pkg/sysagent/tools/mcp.go::MCPRemoveTool.Execute` — removes server/availability; guard readers from stale state.
- `set_agent_permissions` — `pkg/sysagent/tools/agent_permissions.go::AgentPermissionsTool.Execute` — grants; guard readers from stale state.
- `remove_secret` — `pkg/sysagent/tools/secret_remove.go::RemoveSecretTool.Execute` — removes credential reference; guard readers from stale state.
- `select_secret_version` — `pkg/sysagent/tools/secret_version.go::SelectSecretVersionTool.Execute` — changes credential version; guard readers from stale state.
- `knowledge_restructure` — `pkg/knowledge/knowledge_restructure.go::RestructureTool.Execute` — linked files; prove independence across linked notes and collection rules.
- `knowledge_configure` — `pkg/knowledge/knowledge_configure.go::ConfigureTool.Execute` — base-wide rules; prove independence across linked notes and collection rules.
- `create_task` — `pkg/tools/task.go::TaskCreateTool.Execute` — task creation/launch; prove object and lifecycle isolation.
- `update_task` — `pkg/tools/task.go::TaskUpdateTool.Execute` — task mutation; prove object and lifecycle isolation.
- `delete_task` — `pkg/tools/task.go::TaskDeleteTool.Execute` — deletes task; prove object and lifecycle isolation.
- `run_task` — `pkg/tools/run_task.go::TaskRunTool.Execute` — task launch; prove object and lifecycle isolation.
- `create_plan` — `pkg/tools/plan.go::PlanCreateTool.Execute` — writes plan/tasks; prove object and lifecycle isolation.
- `execute_plan` — `pkg/tools/plan.go::PlanExecuteTool.Execute` — starts plan; prove object and lifecycle isolation.
- `update_plan` — `pkg/tools/plan_update.go::PlanUpdateTool.Execute` — plan mutation; prove object and lifecycle isolation.
- `plan_correct` — `pkg/tools/plan_correct.go::PlanCorrectTool.Execute` — plan correction; prove object and lifecycle isolation.
- `stop_plan` — `pkg/tools/stop_plan.go::PlanStopTool.Execute` — plan Stop; prove object and lifecycle isolation.
- `create_agent` — `pkg/sysagent/tools/agent.go::AgentCreateTool.Execute` — agent creation; prove object and lifecycle isolation.
- `update_agent` — `pkg/sysagent/tools/agent.go::AgentUpdateTool.Execute` — changes agent; prove object and lifecycle isolation.
- `delete_agent` — `pkg/sysagent/tools/agent.go::AgentDeleteTool.Execute` — removes agent; prove object and lifecycle isolation.
- `create_workspace` — `pkg/sysagent/tools/workspace.go::WorkspaceCreateTool.Execute` — creates workspace; prove object and lifecycle isolation.
- `update_workspace` — `pkg/sysagent/tools/workspace.go::WorkspaceUpdateTool.Execute` — changes workspace; prove object and lifecycle isolation.
- `delete_workspace` — `pkg/sysagent/tools/workspace.go::WorkspaceDeleteTool.Execute` — removes workspace; prove object and lifecycle isolation.
- `edit_skill` — `pkg/sysagent/tools/skill_edit.go::SkillEditTool.Execute` — revision-gated edit; prove object and lifecycle isolation.
- `send_message` — `pkg/tools/message.go::MessageTool.Execute` — sends message; preserve recipient-visible order and any turn effects.
- `answer_request` — `pkg/tools/answer_request.go::AnswerRequestTool.Execute` — sends reply; preserve recipient-visible order and any turn effects.
- `send_file` — `pkg/tools/send_file.go::SendFileTool.Execute` — delivers file; preserve recipient-visible order and any turn effects.
- `message_parent` — `pkg/tools/message_parent.go::MessageParentTool.Execute` — delivery or park; preserve recipient-visible order and any turn effects.
- `show_to_user` — `pkg/tools/show_to_user.go::ShowToUserTool.Execute` — changes person's view; preserve recipient-visible order and any turn effects.
- `send_email` — `pkg/tools/email.go::SendEmailTool.Execute` — sends mail; preserve recipient-visible order and any turn effects.
- `reply` — `pkg/tools/email.go::ReplyTool.Execute` — sends mail reply; preserve recipient-visible order and any turn effects.
- `create_email_draft` — `pkg/tools/email_compose.go::CreateEmailDraftTool.Execute` — creates draft; preserve recipient-visible order and any turn effects.
- `test_provider` — `pkg/sysagent/tools/provider.go::ProviderTestTool.Execute` — presence checks; prove the check has no shared service or state effects.
- `test_channel` — `pkg/sysagent/tools/channel.go::ChannelTestTool.Execute` — presence checks; prove the check has no shared service or state effects.

### Decided

- `run_retrospective` appends in order.
- `delegate` launches and controls in order; child turns still overlap.
- `ToolSearch` and `Skill` are ordered in every mode.
- `download_email_attachment` is ordered from fetch through save.
- `knowledge_base_create` is ordered in every workspace.
- `knowledge_edit` overlaps only for `append_section` and `replace_body` on different notes; every other mode stays ordered.
- All browser calls are ordered, including passive reads and calls on different tabs.

## Shared state

Calls in two chats can already use `find_skills`, `recall_memory`, `remember` and `knowledge_find` at the same time. Keep their existing shared-state protection; equal searches may fetch twice. Add no scheduling rules for that shared state unless a same-instance pair shows a defect. The scheduler owns only the state of this turn; it keeps result and finish data private per call. B11 covers this under the race detector.

## Files and notes

Only changes take the shared `pkg/task/lock.go::StripedLock.Get` lock, keyed by authorized real path in lowercase and one Unicode form (`pkg/tools/resolvepath.go::PathHandle.RealPath`, V); a collision only delays the other change. Hold the lock through read–modify–write; `write_file` takes it before checking the destination and overwrite condition and holds it through the write. After waiting, check cancellation, resolve and authorize again; return an error if the real path changed. Reads take no lock: each open sees the old or the new file after an atomic replacement (`pkg/tools/resolvepath.go::writeFileAtomicRoot`, `writeFileAtomicHost`, V), not a multi-file snapshot. In one answer, calls with the same key run in reply order, including a read and a change. In one answer, a change (`write_file`, `edit_file`, `append_file`, `knowledge_edit`, `remember`, `create_image`) and a search or list (`grep`, `list_directory`, `library_list`, `knowledge_find`, `knowledge_list`, `recall_memory`, `get_usage`) run in the order sent, without comparing their targets. A read of one note or file still runs together with a change to a different one. Starting pictures for `create_image` are file reads under the same-key rule; its output name is known only at settlement. Hard-link aliases are not covered. Preserve explicit overwrite and the existing note lock (`pkg/knowledge/version.go::WithNoteWriteLock`, V).

## Exits and terminal receipts

- `pkg/agent/started_tool_outcome.go::reserveStartedTool`, `complete`, `cancel` and `showAfterStart` track one start (V). Use an ordered set for concurrent calls. Give each reserved start one terminal decision, before any result checkpoint, and one saved end when storage works. Update the running receipt in place.
- Keep one atomic ownership state per reply slot under `turnState.mu`; the turn claims a slot at the ownership check immediately before its end write. The goroutine that wins the cut fences new starts, cancels unresolved contexts and writes unclaimed started ends in reply order, outside the state lock. It joins, never overtakes, a claimed write via the completion signal in `pkg/agent/started_tool_cut.go::settleCancelledTool`. Wait only to the existing `startedToolCutLimit` (3 s from hard cut), never for a body. A returned save failure keeps the existing error path and the original save error; do not retry or claim a missing end.
- **B7 exception: an accepted Stop with an already-admitted end save still blocked at the hard-cut deadline.** Expiry and ordinary finalization share one atomic terminal claim for the exact turn. If expiry wins, while the old turn still owns its chat queue, publish one existing live save error (not again if the chat already shows an earlier save failure of this turn) followed by one normal `done` with the exact old `turn_id` and `turn_failed: true`, to the same session audience. Use the existing session queue and one shared `done` builder; do not read or write the store at expiry, wait for the error notice to be saved, or fetch or invent `session_tokens_total` (omit it). There is no new frame or saved status. A losing finalizer publishes no live completion. An end whose save had not begun at that deadline counts as expired in the same way as one still being saved; if every end was saved before the deadline, even if that is noticed later, there is no error and the turn gets up to 1 s to send its own `done`.
- The original admitted save may finish silently. Its release does not authorize another write for that slot or a later saved end from that cut. Late old-turn tool ends, results and fallback output cannot publish, with one exception: after the expiry's `done`, the output of one call may still arrive if its save returned before the deadline, with the status that was saved. Neither a returned write nor a late body can produce a second `done`. Leave unsaved ends to existing unfinished-call recovery. This exception does not apply to a stuck body without a blocked save, an ordinary Stop, or generic abandonment. The ordinary Stop and save paths keep their existing timing and ownership, except that a turn whose saves had all returned by the hard cut's deadline gets up to 1 s in total to end by itself before it is abandoned (`pkg/agent/cancel_detach.go::detachStuckTurns`). A turn with an end not saved by then, or still inside a tool body, is abandoned at once.
- Untouched positions have no body or started-call end. Record one non-started refusal/skip where required, in place for a pending approval. Provide protocol skip results if the model continues.

| Exit and current anchor (V) | Already running / reserved | Not yet started |
|---|---|---|
| Polite Stop: `pkg/agent/turn_exit.go::requestGracefulInterrupt`; `pkg/agent/cancel.go::scheduleEscalation` | Entered calls may settle during the grace period. Reserved-only calls get a cancelled end, no body. | Fence starts; keep approval-wait cleanup. |
| Hard cut/abandon: `pkg/agent/turn_exit.go::requestHardAbort`, `MarkAbandoned` | Claim and cancel as above. Only the accepted Stop with a still-blocked, already-admitted end save takes the B7 live expiry path above. | Never start. |
| Time limit or cancelled without a Stop: `pkg/agent/tool_calls_together.go::settleSlot` | A finished call keeps its real result. A call cut off while running gets one cancelled end and one result that says so. If a Stop wins meanwhile, the Stop rows above apply. | One skip result per call, in reply order. A call that was already refused keeps its one answer. |
| New message: `pkg/agent/loop_run_turn_steering.go::dequeueSteeringForContinuation`; `pkg/agent/loop_run_turn_tools.go::finishCall` | Finish entered calls in reply order; close reserved-only slots as skipped. | Skip once, then continue with the message. Do not take a parked turn's resume message. The first call of an answer (reply index 0) starts even when a message is waiting. A Stop still prevents it. From the second call on, a waiting message skips the call as it does today. |
| Park/ordinary end: `pkg/agent/loop_run_turn_tools.go::finishCall`, `finishToolIteration` | Known park/end calls are barriers; an end found at settlement drains entered calls. | No starts or further model request on the ended turn. |
| Before-hook abort: `pkg/agent/loop_run_turn_tools.go::applyQuarantineAndHooks`, `applyApprovalHook` | Drain before an ordinary abort publishes. A hard abort cancels unresolved starts. | Refused position and suffix do not run. |
| After-hook abort: `pkg/agent/loop_run_turn_tools.go::guardAndDispatch` | Close the trigger as failed/aborted; cancel unresolved siblings, without their later hooks. | Never start. |
| Full context: `pkg/agent/tool_result_checkpoint.go::contextWindowExit` | Typed failure for the trigger; cancel unresolved siblings. No invented model admission. | Never start. |
| Line-write failure: `pkg/agent/started_tool_outcome.go::writeStartedReceipt`; `pkg/agent/loop_run_turn_tools.go::persistToolResult`, `recordToolResult` | Start write fails: show the save error and still run the call, as `writeStartedReceipt` does. An end/checkpoint failure follows its release error path and closes unresolved receipts best effort. Leave a saved start without an end unchanged in this process; never claim the missing end. | Start-write error alone does not fence the answer. Preserve the release exit when result persistence fails. |
| Body error/panic: `pkg/tools/registry.go::ToolRegistry.ExecuteWithContext` | One failed call. | Independent calls continue. |
| Process crash: `pkg/agent/boot_ordinary_recovery.go::SteerBootRecovery.interruptRunningToolCalls` | After program restart, a saved start without an end reloads as interrupted. | Never rerun. |
| `browser_steps`: `pkg/agent/browser_steps.go::stepRunner.RunStep`, `startCall` | Runs alone. Preserve nested checks, Stop/new input, result notes and one outer receipt, not one per step. | Wait for the outer outcome. |

Cancellation is not rollback. Check cancellation before committing a file or sending a remote request; the remote service may already have acted. Late bodies cannot publish a result or write chat history. Preserve bounded private cleanup. For a paid image response already returned before the cut, the writer of that slot’s end records usage once without publishing a successful card (`pkg/tools/create_image.go::CreateImageTool.finish`; `pkg/agent/create_image_wire.go::AgentLoop.recordImageCall`, V for the accounting path).

## Chat: live, reload and a second tab

- **Live (V):** `src/store/chat/slices/frames.ts::createFrameSlice` inserts each start once by `call_id` and records its owner. `applyToolCallResultFrame` updates the matching live or baked call. Idle-armed busy clearing checks whether **any** call is running.
- **Display (V):** `src/store/chat/session.ts::bakeToolCallsByOwner` walks `toolCallOrder`. `src/components/chat/ChatScreen.tsx::VirtualAssistantMessageRow` merges saved and live calls by ID; `runningToolNamesForReply` and `runningToolNamesFromLiveContent` read lists, not one call. `src/components/chat/useCurrentTodo.ts::latestLiveChecklist` is checklist-only.
- **Reload/second tab (V):** `pkg/gateway/websocket_replay.go::WSHandler.handleAttachSessionWithAck` sends the cursor tail or a snapshot before releasing held live frames. `recordEmittedIDs` tracks a start separately from its result. `pkg/gateway/history_replay_entry.go::streamReplayState.replayEntry` walks saved calls. `src/store/chat/history-replay.ts::createHistoryFrameOwner` merges an active result into its staged owner by ID; `src/store/chat/history-state.ts::settleStaleLiveCall` upgrades stale running cards from saved ends.
- **Required, not yet tested:** with valid unique IDs, all tabs show the same call order and owner under the reply. A caught-up tab shows every still-running call and never revives a terminal card. Keep the existing frames. Fix only a defect reproduced by B12.
- **B7 live expiry:** the save error is visible, the Stop control disappears, the message box is usable, and no card for the old turn appears to be still running. Reload while the write is held shows the last saved state, not a saved version of this live closure. A new message submitted to the same chat while held uses the existing sending/pending state: it is not received or confirmed until saved, and no new turn starts or replies before release. On release the existing intake saves and confirms it once, then starts one turn with one reply. The live closure does not move input persistence, acknowledgement or execution admission to a different owner.

## Saving — write now, confirm at completion

- Use the same write methods in both builds: `pkg/session/transcript_indexed.go::UnifiedStore.AppendTranscriptAddressed`, `pkg/session/transcript_effects.go::UnifiedStore.SettleToolCall`, and `pkg/session/context_window.go::UnifiedStore.AppendModelMessage`, `CommitWindow` (V). Use the pending record's address for approval resolution or skip; do not append another receipt for it.
- #2486 does not wait for #2487; without it, writes still confirm synchronously. #2486 adds no hook or stub; whichever epic lands second adds the calls to `WaitSaved` and proves B13.
- With #2487, the existing methods write before returning and confirm in the background. Publish written results to the next model request and live chat without waiting for confirmation. Reload and export read the written history without a new wait.
- On the combined build, call `WaitSaved(ctx, sessionID) error` before “done” or final delivery to a chat app or parent, and on Stop after the last tool end. Stop and ordinary exit share one completion boundary and its context, not a cancelled body context. Do not wait between calls or at an approval.
- If disk confirmation fails, the turn does not retry. End with the visible save error, not successful completion (`pkg/agent/turn_exit.go::AgentLoop.reportSessionSaveFailure`, V). Line-write errors keep the release behavior in the exit table.
- #2487 owns crash and power-cut repair. After a failed end write, the visible save error stands and the saved start is unchanged until restart. On boot, `pkg/agent/boot_ordinary_recovery.go::SteerBootRecovery.interruptRunningToolCalls` calls `pkg/session/transcript_effects.go::UnifiedStore.InterruptRunningToolCalls` (V). Never rerun a tool to fill a gap or write a completed result twice.

## Agent guidance and docs

In `pkg/agent/context.go::ContextBuilder.getWorkspaceAndRules`, append these two sentences to item 16 under **Working style**, after “not announcements for every routine tool call” (V):

> Send independent tool calls in one answer.
> Use run_in_background for long commands.

- `docs/internal/design/steering-spec.md`: update the flow, checkpoint 2, skipped-call example and decision row. Check before each start and after ordered settlement. On steering, finish entered calls, skip only unstarted calls, then continue.
- `docs/agents.md` and `docs/tools.md`: explain same-answer overlap, file order, unchanged approvals and background commands.

## BDD and test-first traceability

- RED = fail on the baseline; guard = preserve a release outcome or reject a planted fault. Test plan only; no runs recorded here.
- Use one scripted answer with real dispatch, policy, receipts and replay. Replace external I/O only; put gates inside actual bodies, not at scheduling, frame or stub entry.
- Every test claiming overlap or live/running bodies first proves two bodies inside at once. Use reply IDs and server entry/exit intervals or a two-party meeting point. Prove it **before** Stop, steering, error, reload or other trigger. No sleeps as proof.
- Force serial on the same inputs for every overlap test, including subtests and the captured real-model batches. The overlap assertion must fail, with clean gate release, not a harness timeout. Separate model answers are **not tested**.

| BDD and trace | Given → When → Then | Test file and name | Gate |
|---|---|---|---|
| B1 · S1.1/R1 · happy | Three calls in one answer → middle body finishes first → overlap and start/save/live/model order exactly 1, 2, 3. Each start write precedes its body and each end write returns before its result reaches live chat or the model. | `pkg/agent/tool_calls_together_test.go::TestToolCallsTogether_OverlapAndOrderedReceipts` | RED · every change |
| B2 · S1.1/R1 · alternate | Overlapping reads → ordered call → it runs alone and later calls wait for settlement. Use one barrier guard covering the O list and O modes, including browser calls on different tabs. Keep empty batch, single call, unknown/replaced tool and empty/duplicate-ID serial fallback guards. | same file `TestToolCallsTogether_BarriersAndFallback` | RED for overlap; fallback and classification guards |
| B3 · S1.2/R2 · edge | Same-key changes survive in reply order; a same-key read before or after a change sees the corresponding version. Changes on distinct stripes meet. Every search or list orders against every change of the shared rule, even outside the scanned folder or without an explicit path: `remember` then `recall_memory` finds the new entry, and `knowledge_edit` then `knowledge_find` finds the new text. A read of a different note or file meets a change. | same file `TestToolCallsTogether_FileOrderAndOverlap` | RED |
| B4 · S1.2/R2 · edge | Two helpers change one file → both changes survive. Subtests: missing leaf, symlink, Mac case/Unicode, stripe collision, overwrite/no-overwrite and a changed real path after waiting. | `pkg/tools/file_tool_order_test.go::TestFileToolOrder_ConcurrentHelpersAndPathIdentity` | RED for lost update; real case-insensitive Mac at cut |
| B5 · S1.2/R2 · guard | Different chats change one object → state stays valid or a normal conflict is returned. One case each: task, plan, agent, settings, chat, note, memory. | `pkg/agent/tool_calls_together_objects_test.go::TestToolCallsTogether_OwnObjectConcurrentChanges` | Guard |
| B6 · S2.1/R3 · error | Two bodies meet → new message or polite Stop → no new body; admitted results settle, reserved-only slots close, steering resumes after settlement, and Stop completes only after the last tool end. | `pkg/agent/tool_calls_together_exit_test.go::TestToolCallsTogether_SteerAndPoliteStop` | RED |
| B7 · S2.1/R3 · error | Bodies meet, one then sticks → force settlement and hard-cut/abandon ownership to race, in both winner orders → when saving works, one saved end per started ID in order, no late output; Stop completes after the last end without waiting on the stuck body. Keep the real before-expiry case: the cut demonstrably joins a claimed end write, which is released before the deadline. A returned save failure still exposes its original error. | same file `TestToolCallsTogether_HardCutAndLateResult`, including `a_held_claimed_end_write_joins_the_hard_cut_and_ends_once_in_order` | RED; retain the before-expiry proof |
| B7 · S2.1/R3, R5 · held-save expiry | Bodies meet → accept Stop with a real end write held across hard cut → the exact session audience receives one live save error then one failed `done` for the old turn by the hard-cut bound plus one second, measured from hard cut, not the Stop click. The write stays held through both frames and through submission of the next message. Check the real screen for the visible error, no Stop control, usable Send and no running old card. The next message stays pending, with no confirmation or reply, and reload shows only the last saved history. Release → one save/confirmation and one reply for the next message, no late old live result or second old `done`. Check the raw and reopened history: the admitted write may complete once at its original address; no new write for that slot or later end from the expired cut. | Separate QA-owned held-write and screen checks | RED |
| B7 · S2.1/R3 · release/deadline race | Separately race release of the claimed save against the hard-cut deadline under the race detector. Across 100 repetitions, witness both winner orders and require exactly one normal `done` for the exact old turn on **each** repetition, including after both contenders return. If expiry wins, require its one save error before failed `done`; if release wins, preserve ordinary finalization. This does not replace the real before-expiry or still-held proofs. | Separate QA-owned race check, run with `-count=100` | RED |
| B8 · S2.1/R3 · error | Exercise all exit-table outcomes. For sibling fault cases, prove overlap before error/panic, hook abort or full-window exit. Guard subtests: park and ordinary completion after the last tool end; failed start write shows error and **still runs**; failed end write keeps the saved prefix unchanged; an orphan start after program restart reloads interrupted without rerun. | same file `TestToolCallsTogether_ExitOutcomes` | RED for parallel exits; release save/exit guards |
| B9 · S2.1/R3 · alternate | `browser_steps` between lookups → new input or Stop inside steps → one outer receipt and no crossed barrier. | same file `TestToolCallsTogether_BrowserStepsStayOrdered` | Guard |
| B10 · S2.2/R4 · alternate/error | Two bodies overlap and settle before Ask opens; its timeout starts at open. Subtests: deny, timeout, revoke, last turn quota slot, tool-local quota refusal affects only its own call, exact repeat, oscillation and same-round goal. Verifier caps remain serial. | `pkg/agent/tool_calls_together_test.go::TestToolCallsTogether_ApprovalAndLimits` | RED for live prefix; admission guards |
| B11 · S1.1/R1 · edge | For every T/K tool and eligible mode, run two calls on the same instance under the race detector. Use independent targets for K and verify same-target exclusion. Except for the cases below, prove body overlap through an existing dependency, including a second body finishing first. In all cases assert each call’s own distinct text and, for `create_image`, its own picture. Compare each call ID’s output against independent fixture values, including the returned picture content, not just order, count or filename. | `pkg/gateway/tool_execution_order_test.go::TestBuiltinToolExecutionOrder_CoversRegisteredTools`; `pkg/agent/tool_calls_together_pairs_test.go::TestToolCallsTogether_BuiltinPairs` | Inventory guard; forced serial fails every overlap assertion |
| B12 · S2.3/R5 · happy/edge | Bodies meet → open live chat, reload, attach second tab and reconnect between ends → same IDs/order/states, no revival or duplicate. Reducer guard feeds frames, not simulated body evidence. | `src/store/chat/slices/frames.tool-calls-together.test.ts::keeps interleaved calls by id`; `tests/e2e/tool-calls-together.spec.ts::shows the same running calls in two tabs and after reload` | RED end to end; reducer guard |
| B13 · S2.4/R6 · happy/error | Hold confirmation **after writes** → next model request and live result progress, but “done”, Stop completion and final chat-app or parent delivery wait after the last tool end. Release confirmation → completion; inject its error instead → one visible save error, failed turn, no turn retry or successful final delivery. | `pkg/agent/tool_calls_together_saving_test.go::TestToolCallsTogether_SavingBoundary`; `tests/e2e/tool-calls-together.spec.ts::shows a live result before disk confirmation` | Second landing only: RED without the calls to `WaitSaved`, GREEN with them |
| B14 · S1.3/R7 · happy | Check the two exact sentences in native working guidance; use the hands-on rows to check independent batching, and observe a long command starting as a background job. | `pkg/agent/tool_calls_together_prompt_test.go::TestToolCallsTogether_Guidance`; real-model rows below | RED on old wording |

Before B13, B1 and B8 verify ordered writes, results reaching the live chat and model after the write returns, and the line-write error path. B6–B8 verify that the last tool ends precede successful Stop or turn completion. This does not prove progress before disk confirmation or handling of confirmation failure.

B11 common-gate, result-only cases (no holdable call inside these bodies): `grep`, `read_file`, `list_directory`, `library_list`, `library_read`, `list_mounts`, `list_tasks`, `get_plan`, `list_workspaces`, `get_workspace`, `knowledge_find`, `knowledge_read`, `write_file`, `edit_file`, `append_file`, and `get_goal` with `task_id` (session mode uses its lookup callback). Release both calls from one gate and check their results without claiming overlap. Add no product test hook.

B11 also checks that cancelling one eligible connected request does not cancel its sibling, and that a shared connection failure (including oversize) yields one failure each without a hung turn.

Run scripted rows on each relevant change. At the cut, run CI, independent test-integrity CHECK and exact-commit hands-on; no paid calls in scripted rows. Release guards (V): `pkg/tools/registry_test.go::TestToolRegistry_ExecuteWithContext_PanicRecovery`; `pkg/agent/tool_loop_ctx_done_test.go::TestRunTurn_ToolBatch_TurnContextDone_StopsStartingQueuedCalls`; `pkg/agent/started_tool_lifecycle_6c_uat_test.go::Test6cUAT_UD16_g_CancelRacingDispatchWriteKeepsOneCancelledRecord`; `pkg/agent/started_tool_transcript_6c_uat_test.go::Test6cUAT_UD16_b_UpdatedInPlaceKeepsPositionAndOneCallID`; `pkg/agent/started_tool_failure_6c_uat_test.go::Test6cUAT_F1_DispatchWriteFailurePublishesSessionSaveError`.

| Before landing only: real-model / hands-on | Evidence to keep |
|---|---|
| `tests/e2e/tool-calls-together-real.spec.ts::three web searches in one answer` | Three call IDs in one answer, server intervals with simultaneous work, same result order; serial control red. |
| Same file `reads several notes in one answer` | Correct note IDs/content and overlap; serial control red. |
| Same file `two helpers change the same file` | Both real edits survive with intended file and authority. If claiming simultaneous helper entries, record both at the server; same-file critical sections must not overlap. |
| Same file `creates several images in one answer` | Provider-body overlap, unique files, stable result order, complete usage records; serial control red. Report spend in separate landing evidence. |
| Same file `write a file and list its folder in one answer` | The new file is in the list. |

No numeric speed target. Record body, approval, write and disk-confirmation time for single and grouped calls. If #2486 lands first, measure again after #2487. Independent holdout: note readback, mail attachment display, Stop during two overlapping calls and steering before a serial write. Record what the model and person see.

## Work map

- The architect approved the scope. QA can author RED after these changes; the lead sets one landing date and approves the build plan.
- Backend: one writer owns the scheduler, receipt/Stop paths, tool bodies and turn-side saver. Put the scheduler in new `pkg/agent/tool_calls_together.go`; keep thin calls in `pkg/agent/loop_run_turn_tools.go`. Use `pkg/agent/started_tool_outcome.go`, `pkg/agent/turn_exit.go` and `pkg/agent/browser_steps.go` for their named lifecycle seams. Own `pkg/tools/tool_execution_order.go`, `pkg/tools/registry.go` and the file/tool adapters above.
- Frontend: own only reproduced projection fixes in the chat files cited above. No new contract. One QA writer owns all test files; independent CHECK and hands-on validation. One cut combines the lanes.
- Prompt owner: sole writer at the prompt sites, after code proof. Backend drafts steering and user docs for independent review.
- #2487 owns chat-disk internals. #2486 adds no hook or stub; whichever epic lands second adds the calls to `WaitSaved` and proves B13.
- #2305 overlaps on `pkg/agent/cancel.go`, `pkg/agent/loop_run_turn.go`, `pkg/agent/loop_run_turn_tools.go`, `pkg/agent/loop_run_turn_iterations.go`, `pkg/tools/registry.go`, `pkg/tools/filesystem.go`, `pkg/tools/edit.go`, `pkg/tools/resolvepath.go`, `pkg/tools/create_image.go`, `pkg/tools/mcp_tool.go`, `docs/agents.md` and `docs/tools.md`. Put new logic in new files where possible; keep shared edits thin. Keep shell, Auto and approval-card/Stop routing unchanged here except for the approval barrier seam. Separate branches; whoever lands second resolves overlaps and repeats both approval/Stop checks.

## Order of building

One backend writer follows these steps. QA can author later RED rows while the backend works on earlier rows whose RED is already recorded; no shared test writers or implementation before its RED. Guards keep their release expectations.

1. Split the registry into prepare/body/settle, keep its serial wrapper, then add reply slots, classification and the ordered saver. Green: B1–B2 plus the B11 inventory. QA can write the target and exit rows in parallel with this step.
2. Add path ordering, cross-chat locks and the ownership fence for Stop/steering. Green: B3–B9 for the exit and file cases. QA can write approval, tool-pair and replay cases while these run through RED/GREEN.
3. Wire ordered admission and the eligible tool bodies. Green: B10 and B11 pairs. QA can author replay cases in parallel.
4. Check live, reload and second-tab projection; fix only reproduced defects in its lane. Green: B12. No need to wait for #2487.
5. Apply the prompt and documentation changes after the scheduler proves the guidance. Green: B14. This does not need #2487.
6. #2486 adds no hook or stub; whichever epic lands second adds the calls to `WaitSaved` and proves B13. Cut once for CI and hands-on.

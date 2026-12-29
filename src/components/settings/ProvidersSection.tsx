// ProvidersSection.tsx — Provider UX fixes (supersedes the ADR-031 Track 1
// roster/grouping/terminology choices per docs/internal/specs/provider-ux-fixes-plan.md).
//
// Corrected domain model: a provider is a global, single-instance API config.
// There is exactly ONE config per catalog entry — no "instances", no
// workspace/agent binding, no "Add another". The only real variant axes are
// plan (pay-as-you-go vs Coding Plan) and region (intl/china/us).
//
// Catalog source (ADR-068 FR-037 / T068-05): the registry-fed document from
// GET /api/v1/providers/catalog (src/lib/api.ts::fetchProvidersCatalog), typed
// as the generated CatalogProvider. There is NO bundled catalog (SC-010).
// GET /providers returns configured providers only (FR-011a) — no template
// rows to filter out. The retired refresh-models action is replaced by
// *Check with my account* (FR-031), wired in T068-27.
//
// Implements:
//   FIX-1  no per-company "Add another…" control
//   FIX-2  company group header only when ≥2 configured variants; else a flat row
//   FIX-3  configured-only list; empty state + always-visible "Connect a provider"
//          opens an on-demand picker Sheet (search + catalog grouped by company,
//          excluding already-configured entries)
//   FIX-4  real terminology — "Pay-as-you-go API" / "Coding Plan", no "Standard API"
//   FR-011 exact catalog identity — company group when the id is a catalog id,
//          "Other" otherwise (ADR-067; the alias/self-hosted resolver is deleted)
//   FR-009 Sheet slide-out for config AND connect (no inline expand)
//   FR-013 <BrandIcon> + lettermark fallback
//   FR-014 <BrandDisclaimer> wherever marks appear

import { useState, useMemo, useEffect, useRef } from 'react'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import {
  Eye,
  EyeSlash,
  Plus,
  X,
  Globe,
} from '@phosphor-icons/react'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { IconButton } from '@/components/ui/icon-button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Badge } from '@/components/ui/badge'
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SheetDescription,
} from '@/components/ui/sheet'
import { BrandIcon } from '@/components/ui/brand-icon'
import { BrandDisclaimer } from '@/components/ui/brand-disclaimer'
import {
  fetchProviders,
  configureProvider,
  testProvider,
  signOutProvider,
  deleteProvider,
  getDefaultModel,
  putDefaultModel,
  checkEntitlement,
  getErrorMessage,
  isApiError,
} from '@/lib/api'
import { useUiStore } from '@/store/ui'
import { PROVIDER_HINTS } from '@/lib/constants'
import { planLabel, regionLabel } from '@/lib/providerLabels'
import {
  catalogEndpointHint,
  catalogEntryById,
  catalogGroupName,
  catalogLabel,
  catalogLogoSlug,
  catalogVariantTitle,
} from '@/lib/catalogDisplay'
import { providerCatalogMode } from '@/lib/agents/providerCatalog'
import { providersCatalogQueryOptions } from '@/lib/providersCatalogQuery'
import { DRAFT_DISCARD_PROMPT, draftCloseDecision, type DraftCloseAction } from '@/hooks/use-draft-guard'
import { isReAuthCancelled } from './useReAuthGate'
import { useStepUp } from './useStepUp'
import { ProviderValidationBanner } from '@/components/providers/ProviderValidationBanner'
import { ProviderRow, isEntitlementEligible } from './ProviderRow'
import { SignInDialog } from '@/components/providers/SignInDialog'
import { ManageSignInDialog } from '@/components/providers/ManageSignInDialog'
import { DefaultModelCard } from './DefaultModelCard'
import { ImageModelCard } from './ImageModelCard'
import { useImageModelSetting } from './useImageModelSetting'
import { useSectionSavePart } from './SectionSaveScope'
import { toWriteResponse, checkFormPart, type PartCheck } from './saveOutcome'
import type { FormSavePart } from './useFormSaveBar'
import { RemoveProviderDialog } from './RemoveProviderDialog'
import { ProviderPicker, type PickerSelection } from '@/components/providers/ProviderPicker'
import type { ProviderDetailSelection } from '@/components/providers/ProviderDetailPanel'
import { USABLE_PROVIDER_STATUSES } from '@/lib/providerStatus'
import type { ProviderValidation, Provider } from '@/lib/api/generated/openapi-types'
import type {
  CatalogProvider,
  DefaultModel,
  DefaultModelUpdateRequest,
  ProviderUpdateRequest,
  EntitlementResponse,
} from '@/lib/api/generated/openapi-types'
import { SettingsSelect, usePrimaryVariant } from './SaveBar'
import { useSettingsShell } from './SettingsShellContext'
import { settingsRow } from './settingsSections'
import { useReturnFocus } from './useReturnFocus'
import { SectionLoading } from './SectionLoading'
import { ReadErrorCallout } from './ReadErrorCallout'

// The item shown in the Sheet — either an existing configured provider (configure
// mode) or a catalog entry for first-time setup (connect mode).
type SheetTarget =
  | { mode: 'configure'; provider: Provider; entry?: CatalogProvider }
  | { mode: 'connect'; entry: CatalogProvider }

// Fallback display-name chain shared by the Sheet title and row titles when
// no catalog entry resolved for a provider (e.g. a manual/self-hosted id).
function displayName(provider: Provider | null | undefined, fallbackId: string): string {
  return provider?.display_name ?? provider?.name ?? fallbackId
}

// Resolve the id used for the outgoing PUT. Configure mode always submits
// the STORED provider id verbatim — the backend PUT matches by exact id and
// APPENDS on mismatch, so substituting any other id here would silently fork
// the persisted config into two entries. Connect mode submits the catalog
// entry's id.
function resolveSubmitId(target: SheetTarget): string {
  return target.mode === 'configure' ? target.provider.id : target.entry.id
}

// The per-provider draft-state key (apiKeys/showKey/draftModels/newModel/
// saveValidation) — the catalog entry id when one resolved, else the raw
// provider/target id. Under ADR-067's exact identity (FR-011) a resolved entry
// id IS the stored id, so this key and resolveSubmitId always agree and a
// typed-but-unsaved key or validation banner can never be stranded under a
// stale key by the mutation's onSuccess cleanup.
function sheetDraftKey(target: SheetTarget): string {
  if (target.mode === 'configure') return target.entry?.id ?? target.provider.id
  return target.entry.id
}

interface ProviderGroupItem {
  provider: Provider
  entry?: CatalogProvider
}

interface ProviderGroup {
  group: string
  logoSlug?: string
  items: ProviderGroupItem[]
}

// Group configured providers by company over the fetched catalog. Identity is
// EXACT (ADR-067 FR-011): a row whose id the catalog does not carry — a custom
// endpoint, or an id the registry no longer knows — groups under "Other".
function groupProviders(catalog: CatalogProvider[], providers: Provider[]): ProviderGroup[] {
  const order: string[] = []
  const map = new Map<string, ProviderGroup>()

  for (const provider of providers) {
    const entry = catalogEntryById(catalog, provider.id)
    const group = catalogGroupName(entry)
    if (!map.has(group)) {
      order.push(group)
      map.set(group, {
        group,
        logoSlug: entry ? catalogLogoSlug(entry) : undefined,
        items: [],
      })
    }
    map.get(group)!.items.push({ provider, entry })
  }

  return order.map((g) => map.get(g)!)
}

// ---------------------------------------------------------------------------
// Sub-component: Provider config Sheet (configure OR connect)
// ---------------------------------------------------------------------------

interface ProviderConfigSheetProps {
  target: SheetTarget | null
  open: boolean
  onOpenChange: (open: boolean) => void
  /**
   * FR-069: set when the sheet opens from the provider picker. It holds the
   * picker's opener (Connect a provider), the outermost control to return
   * focus to when this sheet closes.
   */
  handedOpenerRef?: { current: HTMLElement | null }
  apiKeys: Record<string, string>
  setApiKeys: React.Dispatch<React.SetStateAction<Record<string, string>>>
  /**
   * Issue #800 (Bedrock region contract): the per-draft selected AWS
   * region, keyed the same way apiKeys is. Only rendered/read for a row
   * whose catalog entry carries `regions` (CatalogProvider.regions).
   */
  awsRegions: Record<string, string>
  setAwsRegions: React.Dispatch<React.SetStateAction<Record<string, string>>>
  showKey: Record<string, boolean>
  setShowKey: React.Dispatch<React.SetStateAction<Record<string, boolean>>>
  /**
   * Per-draft "what is in the field has already been saved" flag (FR-033,
   * "saved = clean"). Owned by the parent because the successful-save handler
   * lives there; reset the moment the operator types again.
   */
  keySaved: Record<string, boolean>
  setKeySaved: React.Dispatch<React.SetStateAction<Record<string, boolean>>>
  draftModels: Record<string, string[]>
  setDraftModels: React.Dispatch<React.SetStateAction<Record<string, string[]>>>
  newModel: Record<string, string>
  setNewModel: React.Dispatch<React.SetStateAction<Record<string, string>>>
  saveValidation: Record<string, ProviderValidation | undefined>
  setSaveValidation: React.Dispatch<React.SetStateAction<Record<string, ProviderValidation | undefined>>>
  isSaving: boolean
  requestChange: (
    id: string,
    draftKey: string,
    key: string,
    models?: string[],
    custom?: Pick<ProviderUpdateRequest, 'api_base' | 'protocol' | 'region'>,
  ) => void
  testing: Record<string, boolean>
  handleTest: (id: string) => void
  /**
   * ADR-068 US-3: opens the Remove-provider confirmation. Configure mode only —
   * there is nothing to remove until a provider exists.
   */
  onRemove?: (provider: Provider) => void
  /**
   * True while the step-up gate (ADR-0010 WP3: ReAuthDialog in local mode,
   * ConfirmDialog in platform mode — Spec-6 FR-12.2 consent gate) is open on
   * top of this Sheet. The explicit state is defense in depth over Radix's
   * `hideOthers`: `inert` keeps stray Tab focus out of the background Sheet,
   * while `aria-hidden` also covers accessibility-tree consumers (including
   * this repo's test queries) that do not read `inert`.
   */
  obscuredByDialog?: boolean
}

function ProviderConfigSheet({
  target,
  open,
  onOpenChange,
  apiKeys,
  setApiKeys,
  awsRegions,
  setAwsRegions,
  showKey,
  setShowKey,
  keySaved,
  setKeySaved,
  draftModels,
  setDraftModels,
  newModel,
  setNewModel,
  saveValidation,
  setSaveValidation,
  isSaving,
  requestChange,
  testing,
  handleTest,
  onRemove,
  obscuredByDialog,
  handedOpenerRef,
}: ProviderConfigSheetProps) {
  // FR-033: an accidental close (Esc / overlay) with a dirty key does not
  // close — it asks. This flag is the inline "Discard key?" prompt's state.
  // Declared before the `!target` guard so the hook order never changes.
  const [discardPrompt, setDiscardPrompt] = useState(false)

  // A freshly opened sheet never inherits a stale prompt.
  useEffect(() => {
    if (!open) setDiscardPrompt(false)
  }, [open])

  // FR-069: stacked dialogs close one at a time, each returning focus to the
  // control that opened it. The prompt's opener is whatever had focus when
  // the close gesture asked; the sheet's opener is whatever had focus when
  // the sheet opened. A gone opener falls back to the dialog still open (the
  // sheet's first focusable control), else to the section heading.
  const shell = useSettingsShell()
  const sheetRef = useRef<HTMLDivElement>(null)
  const sheetOpenerRef = useRef<HTMLElement | null>(null)
  const promptOpenerRef = useRef<HTMLElement | null>(null)
  const promptWasOpen = useRef(false)
  useEffect(() => {
    const wasOpen = promptWasOpen.current
    promptWasOpen.current = discardPrompt
    if (!wasOpen || discardPrompt || !open) return
    const opener = promptOpenerRef.current
    promptOpenerRef.current = null
    if (opener?.isConnected && sheetRef.current?.contains(opener)) {
      opener.focus()
      return
    }
    sheetRef.current
      ?.querySelector<HTMLElement>('button:not([disabled]), [href], input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])')
      ?.focus()
  }, [discardPrompt, open])
  const askDiscard = () => {
    promptOpenerRef.current = document.activeElement instanceof HTMLElement ? document.activeElement : null
    setDiscardPrompt(true)
  }

  if (!target) return null

  // Determine the provider id and entry in both modes.
  const providerId = target.mode === 'configure' ? target.provider.id : target.entry.id
  const entry = target.entry

  // For the provider object in configure mode.
  const provider = target.mode === 'configure' ? target.provider : null

  // Draft-state key — see sheetDraftKey's doc comment.
  const draftKey = sheetDraftKey(target)

  const catalogMode = provider ? providerCatalogMode(provider) : 'live'
  const hint = PROVIDER_HINTS[providerId] ?? 'Enter your API key'

  // Issue #800 D2-addendum: `provider` is the configured row (null in
  // 'connect' mode, where there is no configured region yet to prefer).
  const sheetTitle = entry ? catalogLabel(entry, provider?.region) : displayName(provider, providerId)
  const sheetDescription =
    target.mode === 'connect'
      ? 'Enter your API key to connect this provider.'
      : 'Update the API key for this provider.'

  const resolvedSubmitId = resolveSubmitId(target)

  // Issue #800 (Bedrock region contract): the catalog row's own region
  // picker (CatalogProvider.regions) — distinct from the Plan/Region
  // view-only pair above, which is the company's plan x region VARIANT
  // (a different provider id per region, e.g. Zhipu AI intl vs china).
  // Defaults to whatever is already persisted on the configured row
  // (provider.region, issue #800's own echoed field), else the catalog's
  // own default region when that default is itself offered, else the
  // first offered region — never invented.
  const awsRegionOptions = entry?.regions ?? []
  const defaultAwsRegion =
    provider?.region ??
    (awsRegionOptions.some((r) => r.id === entry?.region) ? entry?.region : awsRegionOptions[0]?.id) ??
    ''

  // The one place the sheet actually goes away. Clears every per-draft scrap,
  // the typed key included — FR-033 only ever reaches here on a decision that
  // says the draft may be dropped.
  const closeAndClear = () => {
    setDiscardPrompt(false)
    onOpenChange(false)
    setApiKeys((prev) => ({ ...prev, [draftKey]: '' }))
    setKeySaved((prev) => ({ ...prev, [draftKey]: false }))
    setSaveValidation((prev) => ({ ...prev, [draftKey]: undefined }))
    setDraftModels((prev) => {
      const rest = { ...prev }
      delete rest[draftKey]
      return rest
    })
    setNewModel((prev) => ({ ...prev, [draftKey]: '' }))
  }

  /**
   * FR-033's close matrix, applied. `cancel` is the operator saying so out
   * loud (the Cancel button); `esc` / `overlay` are the accidents that used to
   * destroy a pasted key silently. The rule itself lives in
   * `@/hooks/use-draft-guard` so the five spec rows are testable on their own.
   *
   * The Sheet's own X button routes through `esc`: it is a close gesture, not
   * the explicit discard that Cancel is, so it gets the same protection.
   */
  const handleClose = (action: DraftCloseAction) => {
    const decision = draftCloseDecision({
      value: apiKeys[draftKey],
      saved: !!keySaved[draftKey],
      action,
    })
    if (decision.prompt) {
      askDiscard()
      return
    }
    closeAndClear()
  }

  const canSave = (() => {
    const keyChanged = !!(apiKeys[draftKey]?.trim())
    if (catalogMode !== 'manual') return keyChanged
    const modelsChanged = draftModels[draftKey] !== undefined
    return keyChanged || modelsChanged
  })()

  return (
    <Sheet open={open} onOpenChange={(o) => { if (!o) handleClose('esc') }}>
      <SheetContent
        side="right"
        widthClass="w-[90vw] sm:max-w-lg"
        className="p-0"
        data-testid="provider-config-sheet"
        ref={sheetRef}
        // FR-069: when the sheet closes, focus goes back to the control that
        // opened it (Configure), or to the section heading when that control
        // is gone. The sheet is opened by state, not by a Radix Trigger, so
        // Radix's own close handler would focus nothing (its trigger ref is
        // empty) and also blocks the generic focus restore: this handler
        // does the return itself and stops Radix's handler from running.
        onOpenAutoFocus={() => {
          const handed = handedOpenerRef?.current ?? null
          if (handedOpenerRef) handedOpenerRef.current = null
          const active = document.activeElement
          sheetOpenerRef.current = handed ?? (active instanceof HTMLElement && active !== document.body ? active : null)
        }}
        onCloseAutoFocus={(e) => {
          const opener = sheetOpenerRef.current
          sheetOpenerRef.current = null
          if (opener?.isConnected) {
            e.preventDefault()
            opener.focus()
            return
          }
          if (!shell.focusHeading) return
          e.preventDefault()
          shell.focusHeading()
        }}
        // See the ProviderConfigSheetProps.obscuredByDialog doc comment: keep
        // the background Sheet inert and hidden while the step-up dialog is
        // the one true top-level modal.
        aria-hidden={obscuredByDialog ? true : undefined}
        inert={obscuredByDialog ? true : undefined}
        // FR-033: preventDefault keeps Radix from unmounting the sheet, so the
        // prompt renders inside a sheet that never lost focus (WCAG 3.2.1).
        onEscapeKeyDown={(e) => {
          e.preventDefault()
          if (discardPrompt) {
            setDiscardPrompt(false)
            return
          }
          handleClose('esc')
        }}
        // Deliberately onPointerDownOutside, NOT onInteractOutside: the latter
        // also fires on focus-outside, which is exactly what happens when the
        // re-auth dialog opens on top of the sheet — the operator never touched
        // the overlay, so it must not be read as a dismissal.
        onPointerDownOutside={(e) => {
          e.preventDefault()
          if (discardPrompt) return
          handleClose('overlay')
        }}
      >
        <SheetHeader className="px-[var(--space-4)] pr-[var(--space-7)]">
          <div className="flex items-center gap-[var(--space-2)] min-w-0">
            {entry && (
              <BrandIcon
                slug={catalogLogoSlug(entry)}
                size={20}
                decorative
              />
            )}
            <SheetTitle>{sheetTitle}</SheetTitle>
          </div>
        </SheetHeader>
        <SheetDescription className="px-[var(--space-4)] pt-[var(--space-2-5)]">{sheetDescription}</SheetDescription>

        <div className="px-[var(--space-4)] space-y-[var(--space-3)] overflow-y-auto pr-[var(--space-1)] pt-[var(--space-3)]">
          {/* View-only variant info — Plan/Region/Endpoint, derived from the
              fetched CatalogProvider (src/lib/catalogDisplay.ts). */}
          {entry && (
            <Card
              variant="inset"
              className="px-[var(--space-3)] py-[var(--space-2-5)] space-y-[var(--space-2)]"
              data-testid="variant-info"
            >
              <div className="flex flex-wrap gap-x-[var(--space-4)] gap-y-[var(--space-1)] text-[length:var(--type-utility-xs-size)]">
                <div>
                  <span className="text-[var(--color-muted)] mr-[var(--space-1)]">Plan</span>
                  <span
                    className="text-[var(--color-secondary)] font-medium"
                    data-testid="variant-plan"
                  >
                    {planLabel(entry.plan)}
                  </span>
                </div>
                {entry.region && (
                  <div>
                    <span className="text-[var(--color-muted)] mr-[var(--space-1)]">Region</span>
                    <span
                      className="text-[var(--color-secondary)] font-medium"
                      data-testid="variant-region"
                    >
                      {regionLabel(entry.region)}
                    </span>
                  </div>
                )}
                <div className="w-full">
                  <span className="text-[var(--color-muted)] mr-[var(--space-1)]">Endpoint</span>
                  <span
                    className="text-[var(--color-secondary)] font-mono text-[length:var(--type-caption-size)]"
                    data-testid="variant-endpoint"
                  >
                    {catalogEndpointHint(entry)}
                  </span>
                </div>
              </div>
            </Card>
          )}

          {/* AWS region (issue #800), beside the API key entry */}
          {awsRegionOptions.length > 0 && (
            <div>
              <Label
                htmlFor={`aws-region-input-${draftKey}`}
                className="mb-[var(--space-1)] block text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]"
              >
                AWS region
              </Label>
              <SettingsSelect
                id={`aws-region-input-${draftKey}`}
                value={awsRegions[draftKey] ?? defaultAwsRegion}
                onChange={(e) => {
                  setAwsRegions((prev) => ({ ...prev, [draftKey]: e.target.value }))
                }}
                fullWidth
                data-testid={`aws-region-input-${providerId}`}
              >
                {awsRegionOptions.map((r) => (
                  <option key={r.id} value={r.id}>
                    {r.id}
                  </option>
                ))}
              </SettingsSelect>
            </div>
          )}

          {/* API Key input */}
          <div>
            <Label htmlFor={`api-key-input-${draftKey}`} className="mb-[var(--space-2)] block">
              API Key
            </Label>
            <div className="relative">
              <Input
                id={`api-key-input-${draftKey}`}
                type={showKey[draftKey] ? 'text' : 'password'}
                value={apiKeys[draftKey] ?? ''}
                onChange={(e) => {
                  setApiKeys((prev) => ({ ...prev, [draftKey]: e.target.value }))
                  // Typing makes the field dirty again (FR-033).
                  setKeySaved((prev) => ({ ...prev, [draftKey]: false }))
                }}
                placeholder={hint}
                className="pr-[var(--space-5)] font-mono text-[length:var(--type-utility-xs-size)]"
                autoComplete="off"
                data-testid={`api-key-input-${providerId}`}
              />
              <IconButton
                variant="ghost"
                type="button"
                onClick={() =>
                  setShowKey((prev) => ({ ...prev, [draftKey]: !prev[draftKey] }))
                }
                className="absolute right-2.5 top-1/2 h-auto w-auto -translate-y-1/2 p-0 text-[var(--color-muted)] hover:bg-transparent hover:text-[var(--color-secondary)]"
                aria-label={showKey[draftKey] ? 'Hide API key' : 'Show API key'}
              >
                {showKey[draftKey] ? <EyeSlash size={14} /> : <Eye size={14} />}
              </IconButton>
            </div>
          </div>

          {/* Manual model-slug editor — only for configure mode on manual providers */}
          {provider && catalogMode === 'manual' && (() => {
            const models = draftModels[draftKey] ?? provider.models ?? []
            const pendingSlug = (newModel[draftKey] ?? '').trim()
            const addSlug = () => {
              if (!pendingSlug || models.includes(pendingSlug)) return
              setDraftModels((prev) => ({
                ...prev,
                [draftKey]: [...models, pendingSlug],
              }))
              setNewModel((prev) => ({ ...prev, [draftKey]: '' }))
            }
            const removeSlug = (slug: string) => {
              setDraftModels((prev) => ({
                ...prev,
                [draftKey]: models.filter((m) => m !== slug),
              }))
            }
            return (
              <div>
                <Label htmlFor={`add-model-input-${draftKey}`} className="mb-[var(--space-2)] block">
                  Models
                </Label>
                <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] mb-[var(--space-2)]">
                  This provider has no live model list — add the model slugs you want available in the picker.
                </p>
                {models.length > 0 ? (
                  <ul className="flex flex-wrap gap-[var(--space-1)] mb-[var(--space-2)]" data-testid={`model-list-${providerId}`}>
                    {models.map((slug) => (
                      <li key={slug}>
                        <Badge variant="muted" className="gap-[var(--space-1)] font-mono">
                          {slug}
                          <IconButton
                            variant="ghost"
                            type="button"
                            onClick={() => removeSlug(slug)}
                            aria-label={`Remove ${slug}`}
                            data-testid={`remove-model-${providerId}-${slug}`}
                            className="h-auto w-auto p-0 text-[var(--color-muted)] hover:bg-transparent hover:text-[var(--color-error)]"
                          >
                            <X size={10} weight="bold" />
                          </IconButton>
                        </Badge>
                      </li>
                    ))}
                  </ul>
                ) : (
                  <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] mb-[var(--space-2)] italic">
                    No models added yet.
                  </p>
                )}
                <div className="flex gap-[var(--space-2)]">
                  <Input
                    id={`add-model-input-${draftKey}`}
                    value={newModel[draftKey] ?? ''}
                    onChange={(e) =>
                      setNewModel((prev) => ({ ...prev, [draftKey]: e.target.value }))
                    }
                    onKeyDown={(e) => {
                      if (e.key === 'Enter') {
                        e.preventDefault()
                        addSlug()
                      }
                    }}
                    placeholder="e.g. llama-3.1-70b"
                    className="font-mono text-[length:var(--type-utility-xs-size)]"
                    data-testid={`add-model-input-${providerId}`}
                  />
                  <Button
                    variant="outline"
                    size="sm"
                    type="button"
                    onClick={addSlug}
                    disabled={!pendingSlug || models.includes(pendingSlug)}
                    data-testid={`add-model-${providerId}`}
                  >
                    <Plus size={11} /> Add
                  </Button>
                </div>
              </div>
            )
          })()}

          {/* Save-validation banner */}
          {saveValidation[draftKey] && (
            <ProviderValidationBanner
              validation={saveValidation[draftKey]}
              data-testid={`save-validation-banner-${providerId}`}
            />
          )}

          {/* FR-033 inline discard prompt — rendered inside the sheet so the
              question never steals focus from it (WCAG 3.2.1). */}
          {discardPrompt && (
            <Card
              variant="inset"
              role="alertdialog"
              aria-labelledby={`discard-key-title-${draftKey}`}
              aria-describedby={`discard-key-body-${draftKey}`}
              data-testid="discard-key-prompt"
              className="px-[var(--space-3)] py-[var(--space-2-5)] space-y-[var(--space-2)]"
            >
              <p
                id={`discard-key-title-${draftKey}`}
                className="text-[length:var(--type-body-compact-size)] font-medium text-[var(--color-secondary)]"
              >
                {DRAFT_DISCARD_PROMPT.title}
              </p>
              <p id={`discard-key-body-${draftKey}`} className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">
                The key you typed has not been saved yet.
              </p>
              <div className="flex justify-end gap-[var(--space-2)]">
                <Button
                  variant="outline"
                  size="sm"
                  autoFocus
                  onClick={() => setDiscardPrompt(false)}
                  data-testid="discard-key-keep"
                >
                  {DRAFT_DISCARD_PROMPT.cancel}
                </Button>
                <Button
                  variant="destructive"
                  size="sm"
                  onClick={closeAndClear}
                  data-testid="discard-key-discard"
                >
                  {DRAFT_DISCARD_PROMPT.confirm}
                </Button>
              </div>
            </Card>
          )}

          {/* Footer actions. U5-2: the row wraps at 390 px so nothing scrolls sideways;
              the save group keeps to the right, away from Remove provider (ADR-068 US-3). */}
          <div className="flex flex-wrap items-center justify-between gap-[var(--space-2)] pt-[var(--space-2)]">
            <div className="flex flex-wrap gap-[var(--space-2)]">
              {provider && provider.status === 'connected' && (
                <Button
                  variant="ghost"
                  type="button"
                  onClick={() => handleTest(providerId)}
                  actionState={testing[providerId] ? 'pending' : 'idle'}
                  title="Re-test the connection"
                  className="h-auto w-auto p-0 text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] hover:bg-transparent hover:text-[var(--color-secondary)]"
                >
                  Test connection
                </Button>
              )}
              {/* ADR-068 US-3 — destructive, so text tier and far from Save. */}
              {provider && onRemove && (
                <Button
                  variant="ghost"
                  type="button"
                  onClick={() => onRemove(provider)}
                  className="h-auto w-auto p-0 text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] hover:bg-transparent hover:text-[var(--color-error)]"
                  data-testid={`remove-provider-btn-${providerId}`}
                >
                  Remove provider
                </Button>
              )}
            </div>
            <div className="ml-auto flex gap-[var(--space-2)]">
              <Button
                variant="outline"
                size="sm"
                onClick={() => handleClose('cancel')}
                data-testid={`cancel-provider-${providerId}`}
              >
                Cancel
              </Button>
              <Button
                size="sm"
                onClick={() => {
                  const key = (apiKeys[draftKey] ?? '').trim()
                  const models =
                    catalogMode === 'manual' && provider
                      ? (draftModels[draftKey] ?? provider.models ?? [])
                      : undefined
                  // Issue #800: send the selected AWS region whenever this
                  // row's catalog entry offers a region picker — not only
                  // for a custom row, so `custom` here means "extra
                  // identity fields beyond key/model", not "custom endpoint".
                  const region = awsRegionOptions.length > 0 ? (awsRegions[draftKey] ?? defaultAwsRegion) : undefined
                  requestChange(resolvedSubmitId, draftKey, key, models, region ? { region } : undefined)
                }}
                disabled={isSaving || !canSave}
                data-testid={`save-provider-${providerId}`}
              >
                {target.mode === 'connect' ? 'Connect' : (catalogMode === 'manual' ? 'Save' : 'Save & Connect')}
              </Button>
            </div>
          </div>
        </div>

        {/* Disclaimer */}
        {entry && (
          <div className="mt-[var(--space-4)] pt-[var(--space-3)] border-t border-[var(--color-border)]">
            <BrandDisclaimer />
          </div>
        )}
      </SheetContent>
    </Sheet>
  )
}

// ---------------------------------------------------------------------------
// Main ProvidersSection
// ---------------------------------------------------------------------------

export function ProvidersSection() {
  const primaryVariant = usePrimaryVariant()
  const { addToast } = useUiStore()
  const queryClient = useQueryClient()
  const stepUp = useStepUp()
  const imageModel = useImageModelSetting()
  // A provider change can also change the image model's state and the list of
  // image models, so they are read again together with the rows.
  const refreshProviders = () => {
    queryClient.invalidateQueries({ queryKey: ['providers'] })
    imageModel.refresh()
  }

  // Sheet state
  const [sheetTarget, setSheetTarget] = useState<SheetTarget | null>(null)
  const [sheetOpen, setSheetOpen] = useState(false)

  // Picker Sheet state (FIX-3) — the SHEET is local; what it contains is the
  // one shared <ProviderPicker> onboarding step 3 renders (ADR-068 FR-021).
  const [pickerOpen, setPickerOpen] = useState(false)
  // FR-069: Cancel or Escape on the picker returns focus to Connect a
  // provider; moving on from the picker hands that opener to what opens next.
  const pickerFocus = useReturnFocus()
  const configOpenerRef = useRef<HTMLElement | null>(null)
  const closePickerMovingOn = (toConfigSheet: boolean) => {
    const opener = pickerFocus.handOff()
    configOpenerRef.current = toConfigSheet ? opener : null
    setPickerOpen(false)
  }

  // ADR-068 US-3/US-4 state: the Remove confirmation and the default-model
  // selector, the latter openable from the card or from a row action.
  const [removeTarget, setRemoveTarget] = useState<Provider | null>(null)
  const [changingDefault, setChangingDefault] = useState(false)
  const [defaultFilterId, setDefaultFilterId] = useState<string | undefined>(undefined)

  const [apiKeys, setApiKeys] = useState<Record<string, string>>({})
  // Issue #800 (Bedrock region contract): per-draft selected AWS region.
  const [awsRegions, setAwsRegions] = useState<Record<string, string>>({})
  const [showKey, setShowKey] = useState<Record<string, boolean>>({})
  // FR-033 "saved = clean": true once the draft under this key has been saved,
  // cleared the moment the operator types again. Never holds the key itself.
  const [keySaved, setKeySaved] = useState<Record<string, boolean>>({})
  const [testing, setTesting] = useState<Record<string, boolean>>({})
  const [saveValidation, setSaveValidation] = useState<Record<string, ProviderValidation | undefined>>({})
  const [testValidation, setTestValidation] = useState<Record<string, ProviderValidation | undefined>>({})
  const [draftModels, setDraftModels] = useState<Record<string, string[]>>({})
  const [newModel, setNewModel] = useState<Record<string, string>>({})

  // ADR-068 FR-031/T068-27 — "Check with my account", keyed by provider id.
  const [entitlements, setEntitlements] = useState<Record<string, EntitlementResponse>>({})
  const [checkingEntitlement, setCheckingEntitlement] = useState<Record<string, boolean>>({})
  const [entitlementErrors, setEntitlementErrors] = useState<Record<string, string | undefined>>({})


  // Sign-in dialog state (ADR-068 §8b, T068-33) — which provider row's
  // SignInDialog is open, if any.
  const [signInTarget, setSignInTarget] = useState<{ id: string; label: string } | null>(null)
  const [signInOpen, setSignInOpen] = useState(false)

  // Manage dialog state (ADR-068 FR-034, T068-26) — the surface a sign-in
  // row's Manage action opens once it has connected at least once:
  // ManageSignInDialog for `signed_in` (account + Sign out). An `expired` row
  // opens the ordinary SignInDialog via handleManage below (WU-24, founder
  // 2026-10-14: the re-sign-in status surface shipped only for the retired
  // CLI model providers — deleted outright), since an expired device-code
  // session genuinely needs a fresh approval.
  const [manageTarget, setManageTarget] = useState<{ id: string; label: string; accountLabel?: string } | null>(null)

  const {
    data: providers = [],
    isLoading,
    isError: providersError,
    error: providersReadError,
    refetch: refetchProviders,
    isFetching: providersFetching,
  } = useQuery({
    queryKey: ['providers'],
    queryFn: fetchProviders,
  })

  // Registry-fed catalog (ADR-068 FR-037). The ETag re-validation cadence
  // (Settings open + every 15 min) is the shared policy in
  // providersCatalogQuery.ts — never re-specified at a call site.
  const {
    data: catalogDoc,
    isLoading: catalogLoading,
    isError: catalogError,
    refetch: refetchCatalog,
  } = useQuery(providersCatalogQueryOptions())
  const catalog = useMemo(() => catalogDoc?.providers ?? [], [catalogDoc])

  // ADR-068 FR-018: the global default model. A fresh install has none and the
  // GET answers 404 — that is the "not set yet" state, NOT a failure, so it
  // resolves to null instead of rejecting into an error toast.
  //
  // O11: any OTHER failure (5xx, network) is a real fetch failure, not
  // evidence there is no default — it must NOT render as the same "not set"
  // copy as a genuine 404, or an operator could act on that false belief and
  // clobber a default that was there all along. `isError` distinguishes the
  // two so DefaultModelCard can render its own distinct error state; the
  // query keeps the package-wide bounded retry (shouldRetryQuery, queryClient.ts)
  // rather than retrying forever.
  const {
    data: defaultModel = null,
    isLoading: defaultModelLoading,
    // G2-F1: only a failed first read is the card's error state. A failed
    // refresh keeps the known default (for example a Save's acknowledged
    // answer) on screen, so a newer pick still compares against it.
    isLoadingError: defaultModelError,
  } = useQuery({
    queryKey: ['default-model'],
    queryFn: async () => {
      try {
        return await getDefaultModel()
      } catch (err) {
        if (isApiError(err) && err.status === 404) return null
        throw err
      }
    },
  })

  const { mutateAsync: applyChange, isPending: isSaving } = useMutation({
    mutationFn: ({ id, key, models, custom, token }: {
      id: string
      draftKey: string
      key: string
      models?: string[]
      custom?: Pick<ProviderUpdateRequest, 'api_base' | 'protocol' | 'region'>
      token?: string
    }) => configureProvider(id, key === '' ? undefined : key, undefined, undefined, token, models, custom),
    // Destructure `draftKey` (NOT `id`) — the draft-state key set by
    // requestChange, so the typed key / validation banner is cleared under the
    // SAME key the Sheet is reading from, regardless of which literal id the
    // PUT actually submitted (BUG #2: previously cleared by mutation `id`,
    // which can diverge from the draft key on alias storage).
    onSuccess: (provider, { draftKey, key }) => {
      refreshProviders()
      // FR-031's eviction rule mirrored client-side: a PUT that actually
      // changed the key invalidates any entitlement result already shown for
      // this row — the previous "Check with my account" result was made
      // against a key that no longer applies.
      if (key !== '') {
        setEntitlements((prev) => {
          if (!(provider.id in prev)) return prev
          const rest = { ...prev }
          delete rest[provider.id]
          return rest
        })
      }
      const validation = provider.validation
      if (validation?.outcome === 'invalid_key') {
        // invalid_key is the ONE outcome the contract says blocks a usable
        // provider. Do NOT report a green success — surface an error and keep
        // the sheet open with the banner so the user can correct the key.
        setSaveValidation((prev) => ({ ...prev, [draftKey]: validation }))
        addToast({
          message: validation.message ?? 'Key rejected — the provider was saved but will not work until you fix the key',
          variant: 'error',
        })
      } else if (validation && validation.outcome !== 'valid') {
        // Non-blocking outcomes (no_credit / unreachable / restricted): saved
        // successfully; keep the sheet open so the amber warning banner is
        // visible. (Unchanged from prior behavior.)
        setSaveValidation((prev) => ({ ...prev, [draftKey]: validation }))
        addToast({ message: 'Provider saved', variant: 'success' })
      } else {
        setSaveValidation((prev) => ({ ...prev, [draftKey]: undefined }))
        addToast({ message: 'Provider saved', variant: 'success' })
        setSheetOpen(false)
      }
      setApiKeys((prev) => ({ ...prev, [draftKey]: '' }))
      // The draft is now on the server: closing the sheet loses nothing
      // (FR-033, "saved = clean").
      setKeySaved((prev) => ({ ...prev, [draftKey]: true }))
    },
    onError: (err: Error) => {
      addToast({ message: getErrorMessage(err, 'Provider save failed'), variant: 'error' })
    },
  })

  // requestChange runs the edit through the step-up gate (ADR-0010 WP3):
  // ReAuthDialog + a replayed consent token in local mode, ConfirmDialog with
  // no token in platform mode. The actual PUT only fires once the operator
  // stands behind it.
  const requestChange = (
    id: string,
    draftKey: string,
    key: string,
    models?: string[],
    custom?: Pick<ProviderUpdateRequest, 'api_base' | 'protocol' | 'region'>,
  ) => {
    setSaveValidation((prev) => ({ ...prev, [draftKey]: undefined }))
    void stepUp
      .gate(
        (token) => applyChange({ id, draftKey, key, models, custom, token }),
        {
          title: 'Save this API key?',
          body: 'The key is stored encrypted and used for every request Omnipus sends to this provider. Any key already stored for it is replaced.',
          confirmLabel: 'Save API key',
        },
      )
      .catch((err: unknown) => {
        // A dismissed dialog is a no-op, not a failure. A real save failure
        // already surfaced its toast via the mutation's onError above.
        if (isReAuthCancelled(err)) return
      })
  }

  const handleTest = async (id: string) => {
    setTesting((prev) => ({ ...prev, [id]: true }))
    setTestValidation((prev) => ({ ...prev, [id]: undefined }))
    try {
      const result = await testProvider(id)
      if (result.success) {
        if (result.validation && result.validation.outcome !== 'valid') {
          setTestValidation((prev) => ({ ...prev, [id]: result.validation }))
        }
        addToast({ message: 'Connection successful', variant: 'success' })
        refreshProviders()
      } else {
        addToast({ message: result.error ?? 'Connection failed', variant: 'error' })
      }
    } catch (err) {
      addToast({ message: getErrorMessage(err, 'Connection test failed'), variant: 'error' })
    } finally {
      setTesting((prev) => ({ ...prev, [id]: false }))
    }
  }

  // ── ADR-068 FR-031/T068-27 — "Check with my account" ────────────────────
  //
  // A second click on a provider that already has a result is a no-op: FR-031's
  // own client-side half of "cached" is never re-asking the server for a
  // result it is already holding (the backend's own process-cache is what the
  // Go integration test's "cached: true, no upstream request" covers).
  //
  // Edge case (docs/internal/specs/adr-068-providers-ux-spec.md, "Deleting a
  // provider while Check is in flight"): the in-flight result is discarded on
  // arrival if the row no longer exists. `providers` here is a closure over
  // the query's last render, which can be stale by the time this resolves —
  // reading the LIVE cache at completion time is what makes the discard
  // correct rather than racy.
  const { mutate: runEntitlementCheck } = useMutation({
    mutationFn: (id: string) => checkEntitlement(id),
    onMutate: (id: string) => {
      setCheckingEntitlement((prev) => ({ ...prev, [id]: true }))
      setEntitlementErrors((prev) => ({ ...prev, [id]: undefined }))
    },
    onSuccess: (result, id) => {
      setCheckingEntitlement((prev) => ({ ...prev, [id]: false }))
      const current = queryClient.getQueryData<Provider[]>(['providers']) ?? []
      if (!current.some((p) => p.id === id)) return // discarded — row no longer exists
      setEntitlements((prev) => ({ ...prev, [id]: result }))
    },
    onError: (err: Error, id: string) => {
      setCheckingEntitlement((prev) => ({ ...prev, [id]: false }))
      setEntitlementErrors((prev) => ({ ...prev, [id]: getErrorMessage(err, 'could not fetch upstream model list') }))
    },
  })

  const handleCheckEntitlement = (id: string) => {
    if (entitlements[id]) return // already have a result — no new request (FR-031's DoD)
    runEntitlementCheck(id)
  }

  const openConfigureSheet = (provider: Provider) => {
    const entry = catalogEntryById(catalog, provider.id)
    setSheetTarget({ mode: 'configure', provider, entry })
    setSheetOpen(true)
  }

  const openConnectSheet = (entry: CatalogProvider) => {
    setSheetTarget({ mode: 'connect', entry })
    setSheetOpen(true)
  }

  const openPicker = () => {
    setPickerOpen(true)
  }

  const openSignInDialog = (id: string, label: string) => {
    setSignInTarget({ id, label })
    setSignInOpen(true)
  }

  const { mutate: doSignOut, isPending: isSigningOut } = useMutation({
    mutationFn: (id: string) => signOutProvider(id),
    onSuccess: (result) => {
      refreshProviders()
      if (result.success) {
        addToast({ message: 'Signed out', variant: 'success' })
        // Close the Manage dialog on a real success — a failure leaves it
        // open (with the error toast) so the operator can retry.
        setManageTarget(null)
      } else {
        addToast({ message: result.error ?? 'Sign out failed', variant: 'error' })
      }
    },
    onError: (err: Error) => {
      addToast({ message: getErrorMessage(err, 'Sign out failed'), variant: 'error' })
    },
  })

  // ADR-068 FR-034 — the Manage action for a sign-in row that has connected
  // at least once. `signed_in` opens the account/sign-out view; `expired`
  // opens a fresh SignInDialog, since an expired device-code session needs a
  // brand new approval, not a status re-check (WU-24, founder 2026-10-14:
  // the status-only re-sign-in dialog existed only for the retired CLI
  // model providers and is deleted outright).
  const handleManage = (provider: Provider, label: string) => {
    if (provider.status === 'signed_in') {
      setManageTarget({ id: provider.id, label, accountLabel: provider.account_label })
      return
    }
    // Defensive fallback: signInActionLabel() maps `connected` to "Manage"
    // for exhaustiveness, but a sign-in row never actually carries it — and
    // since WU-24 an `unknown-provider` sign-in row renders no action at all
    // (ProviderRow), so it cannot reach here. Route to the ordinary sign-in
    // flow rather than leaving the click inert.
    openSignInDialog(provider.id, label)
  }

  // ── ADR-068 US-3 — removal ────────────────────────────────────────────────
  //
  // There is no Undo and no client-side retention of the key (FR-017): the
  // success toast carries a message and NOTHING else, and the only follow-up
  // request is the refetch of the two queries the removal invalidated. The
  // DELETE response is authoritative for the post-removal state (FR-012), so
  // the dialog closes on it rather than on an optimistic guess.
  const { mutate: removeProvider, isPending: isRemoving } = useMutation({
    mutationFn: ({ id, newDefault }: { id: string; newDefault?: DefaultModelUpdateRequest }) =>
      deleteProvider(id, newDefault),
    onSuccess: (result, { id }) => {
      setRemoveTarget(null)
      setSheetOpen(false)
      refreshProviders()
      // An agent on the default model or on the removed provider reads differently now.
      queryClient.invalidateQueries({ queryKey: ['agents'] })
      if (result.default_changed) {
        queryClient.invalidateQueries({ queryKey: ['default-model'] })
        queryClient.invalidateQueries({ queryKey: ['config'] })
      }
      // The row is gone — its stale entitlement bookkeeping goes with it
      // (the process-side cache eviction is the server's; this is ours).
      setEntitlements((prev) => {
        if (!(id in prev)) return prev
        const rest = { ...prev }
        delete rest[id]
        return rest
      })
      setEntitlementErrors((prev) => {
        if (!(id in prev)) return prev
        const rest = { ...prev }
        delete rest[id]
        return rest
      })
      addToast({ message: 'Provider removed', variant: 'success' })
    },
    onError: (err: Error) => {
      addToast({ message: getErrorMessage(err, 'Could not remove the provider'), variant: 'error' })
    },
  })

  // ── ADR-068 US-4 — the default model ─────────────────────────────────────
  // Settings redesign #1519 (FR-010, FR-019): a picked default model is a
  // draft on the Providers Save bar; Save sends it with PUT
  // /providers/default-model (no password, spec "Sections and their endpoints").
  const [defaultDraft, setDefaultDraft] = useState<DefaultModelUpdateRequest | null>(null)
  const defaultChanged =
    defaultDraft !== null &&
    (defaultDraft.provider !== defaultModel?.provider ||
      defaultDraft.model !== defaultModel?.model ||
      (defaultDraft.reasoning_effort ?? defaultModel?.reasoning_effort ?? '') !== (defaultModel?.reasoning_effort ?? ''))
  const shownDefault = defaultChanged && defaultDraft
    ? { ...defaultModel, provider: defaultDraft.provider, model: defaultDraft.model, reasoning_effort: defaultDraft.reasoning_effort ?? defaultModel?.reasoning_effort, context_window: undefined, window_source: undefined, window_unknown: undefined } as DefaultModel
    : defaultModel
  const sentDefault = useRef<DefaultModelUpdateRequest | null>(null)
  // The draft as the Save sent it: only that draft is cleared when the Save
  // ends saved; a pick made meanwhile stays a draft (CR-04).
  const submittedDefault = useRef<DefaultModelUpdateRequest | null>(null)
  const sentDefaultBefore = useRef<string | null>(null)
  // CR-05: the saved-state check compares the whole default: provider, model
  // and reasoning effort. An omitted effort keeps the stored one, so the
  // write's effort is the draft's or, when omitted, the one before.
  // The text also shows in "changed somewhere else": an unset effort is left out.
  const defaultTuple = (provider: string, model: string, effort: string | undefined) =>
    effort ? `${provider}/${model}, effort ${effort}` : `${provider}/${model}`
  const defaultPart: FormSavePart = {
    id: 'default-model',
    count: defaultChanged ? 1 : 0,
    invalidCount: 0,
    write: () => {
      const pair = defaultDraft as DefaultModelUpdateRequest
      submittedDefault.current = pair
      sentDefault.current = { ...pair, reasoning_effort: pair.reasoning_effort ?? defaultModel?.reasoning_effort ?? '' }
      sentDefaultBefore.current = defaultModel
        ? defaultTuple(defaultModel.provider, defaultModel.model, defaultModel.reasoning_effort)
        : null
      return toWriteResponse(() => putDefaultModel(pair))
    },
    // C-6: this writer does not record failed applies, so a read equal to
    // the old pair never proves "not saved"; it stays unknown.
    check: async (): Promise<PartCheck> => {
      const sent = sentDefault.current
      if (!sent) return { kind: 'unknown' }
      let fresh: DefaultModel | null = null
      const result = await checkFormPart(
        [{ key: 'providers.default_model', label: 'Default model', draft: defaultTuple(sent.provider, sent.model, sent.reasoning_effort), before: sentDefaultBefore.current, recorded: false }],
        async () => {
          const read = await getDefaultModel()
          fresh = read
          return defaultTuple(read.provider, read.model, read.reasoning_effort)
        },
      )
      // Changed elsewhere: the read pair becomes the saved pair; the draft stays.
      if (result.kind === 'changed-elsewhere' && fresh) queryClient.setQueryData(['default-model'], fresh)
      return result
    },
    onOutcome: (outcome) => {
      if (outcome.kind !== 'saved' && outcome.kind !== 'saved-not-in-use') return
      // G2-F1: the acknowledged PUT answer (putDefaultModel's validated
      // DefaultModel) is the saved baseline at once, so a newer pick equal to
      // the old default stays a draft; the refetch below is for freshness only.
      if (outcome.kind === 'saved' && outcome.body) queryClient.setQueryData(['default-model'], outcome.body as DefaultModel)
      const submitted = submittedDefault.current
      setDefaultDraft((d) =>
        d &&
        submitted &&
        (d.provider !== submitted.provider || d.model !== submitted.model || (d.reasoning_effort ?? '') !== (submitted.reasoning_effort ?? ''))
          ? d
          : null,
      )
      queryClient.invalidateQueries({ queryKey: ['default-model'] })
      // Effort levels: chats and agents riding the default read its effort from the config.
      queryClient.invalidateQueries({ queryKey: ['config'] })
      // An agent without its own model is listed with the default one: the chat's model box shows it.
      queryClient.invalidateQueries({ queryKey: ['agents'] })
      // backs_default moves with it, so the rows are stale too.
      queryClient.invalidateQueries({ queryKey: ['providers'] })
    },
    discard: () => setDefaultDraft(null),
  }
  const { outcome: defaultOutcome, ownBar } = useSectionSavePart(defaultPart)

  // FR-019's row action: the same selector as the card, pre-filtered to one row.
  const openSetAsDefault = (provider: Provider) => {
    setDefaultFilterId(provider.id)
    setChangingDefault(true)
  }

  // ── The shared picker's selections (FR-021) ───────────────────────────────
  //
  // A tile or list row opens the second-level panel and comes back through
  // `handleProviderConfirm`; only Recent and Custom settle anything here.
  const handlePickerSelect = (picked: PickerSelection) => {
    if (picked.kind === 'recent') {
      // Same FR-005 fork as handleProviderConfirm: a sign_in row has no key,
      // so Recent must not drop it into the API-key Sheet either.
      const recentEntry = catalogEntryById(catalog, picked.provider.id)
      closePickerMovingOn(!recentEntry?.auth_methods.includes('sign_in'))
      if (recentEntry?.auth_methods.includes('sign_in')) {
        openSignInDialog(
          picked.provider.id,
          catalogVariantTitle(recentEntry),
        )
        return
      }
      openConfigureSheet(picked.provider)
      return
    }
    if (picked.kind === 'custom') {
      // The Custom endpoint panel already collected everything the PUT needs —
      // id, base URL, protocol and key — so this goes straight to the re-auth
      // gate rather than through a second form that would re-ask for the key.
      closePickerMovingOn(false)
      requestChange(picked.draft.id, picked.draft.id, picked.draft.api_key, undefined, {
        api_base: picked.draft.api_base,
        protocol: picked.draft.protocol,
      })
    }
  }

  // ADR-068 FR-005: the detail panel's own *Sign in* button, which resolves a
  // company + sign-in method to ONE catalog id (openai-chatgpt / codex-cli /
  // github-copilot). Without this the button renders and does nothing.
  const handlePickerSignIn = (providerId: string) => {
    const entry = catalog.find((c) => c.id === providerId)
    closePickerMovingOn(false)
    openSignInDialog(providerId, entry ? catalogLabel(entry) : providerId)
  }

  // The panel resolved plan x region x auth method to ONE catalog id.
  //
  // `sign_in` lands here too and opens the same sheet: the Settings sign-in
  // panel is T068-26's deliverable and replaces this sheet's body for those
  // rows. Routing it to the provider's own sheet keeps the seam visible
  // instead of leaving *Continue* inert.
  const handleProviderConfirm = (confirmed: ProviderDetailSelection) => {
    const entry = catalog.find((c) => c.id === confirmed.providerId)
    if (!entry) {
      setPickerOpen(false)
      return
    }
    closePickerMovingOn(!entry.auth_methods.includes('sign_in'))
    // ADR-068 FR-005: a catalog row offering sign_in (openai-chatgpt /
    // codex-cli / github-copilot) opens the SignInDialog directly — there is
    // no key to type, so routing it to the API-key connect Sheet would leave
    // the user staring at a field they cannot fill.
    if (entry.auth_methods.includes('sign_in')) {
      openSignInDialog(entry.id, catalogLabel(entry))
      return
    }
    if (confirmed.apiKey) {
      setApiKeys((prev) => ({ ...prev, [entry.id]: confirmed.apiKey as string }))
    }
    openConnectSheet(entry)
  }

  // GET /providers returns configured providers only (ADR-068 FR-011a).
  const groups = groupProviders(catalog, providers)
  const hasConfigured = providers.length > 0

  // FR-019: only a provider that can serve a turn is offered the row action.
  const canBeDefault = (provider: Provider) => USABLE_PROVIDER_STATUSES.includes(provider.status)

  return (
    <div className="space-y-[var(--space-3)]">
      <div className="flex items-start justify-between gap-[var(--space-2-5)]" {...settingsRow('Model providers')}>
        <div>
          <h3 className="font-headline font-bold text-base text-[var(--color-secondary)]">Model providers</h3>
          <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] mt-[var(--space-0-5)]">
            API keys are stored encrypted in credentials.json — never in config.json.
          </p>
        </div>
        {/* Connect a provider — always available once at least one provider is
            configured (FIX-3: there was previously no way to add a provider
            after the first), and also on a fetch error so the CTA stays
            reachable even though the body below suppresses the empty-state's
            own copy of this button to avoid showing two conflicting messages
            at once. */}
        {(hasConfigured || providersError) && (
          <Button
            variant={primaryVariant}
            size="sm"
            onClick={openPicker}
            className="h-8 px-[var(--space-2-5)] text-[length:var(--type-utility-xs-size)] shrink-0 gap-[var(--space-1)]"
            data-testid="connect-provider-btn"
          >
            <Plus size={12} weight="bold" /> Connect a provider
          </Button>
        )}
      </div>

      {/* ADR-068 FR-019 — the default-model control lives HERE and nowhere
          else, and it is the first card on the screen. */}
      <DefaultModelCard
        defaultModel={shownDefault}
        providers={providers}
        catalog={catalogDoc}
        catalogLoading={catalogLoading}
        status={defaultModelLoading ? 'loading' : defaultModelError ? 'error' : 'ready'}
        filterToProviderId={defaultFilterId}
        changing={changingDefault}
        onChangingChange={(next) => {
          setChangingDefault(next)
          if (!next) setDefaultFilterId(undefined)
        }}
        onChange={(pair) => {
          setDefaultDraft(pair)
          setChangingDefault(false)
          setDefaultFilterId(undefined)
        }}
      />
      {defaultOutcome}

      <ImageModelCard {...imageModel.card} providers={providers} catalog={catalogDoc} />
      {imageModel.outcome}

      {providersError ? (
        <ReadErrorCallout
          title="The providers could not be loaded"
          error={providersReadError}
          onRetry={() => void refetchProviders()}
          retrying={providersFetching}
          data-testid="providers-error"
        />
      ) : isLoading ? (
        <SectionLoading label="Providers" />
      ) : hasConfigured ? (
        /* ── Configured-only list, grouped only when a company has ≥2
             configured variants (FIX-2); a single configured provider is a
             flat row with its own BrandIcon + entry.label. ── */
        <div className="space-y-[var(--space-3)]">
          {groups.map((group) => {
            if (group.items.length === 1) {
              const { provider, entry } = group.items[0]
              // Issue #800 D2-addendum: the provider card title must reflect
              // the row's CONFIGURED AWS region, not the catalog's default.
              const title = entry ? catalogLabel(entry, provider.region) : displayName(provider, provider.id)
              return (
                <ProviderRow
                  key={provider.id}
                  provider={provider}
                  entry={entry}
                  title={title}
                  showIcon
                  onConfigure={() => openConfigureSheet(provider)}
                  onSignIn={() => openSignInDialog(provider.id, title)}
                  onManage={() => handleManage(provider, title)}
                  signingIn={signInOpen && signInTarget?.id === provider.id}
                  testValidation={testValidation[provider.id]}
                  isDefault={defaultModel?.provider === provider.id}
                  onSetAsDefault={canBeDefault(provider) ? () => openSetAsDefault(provider) : undefined}
                  onCheckEntitlement={isEntitlementEligible(provider) ? () => handleCheckEntitlement(provider.id) : undefined}
                  checkingEntitlement={checkingEntitlement[provider.id]}
                  entitlement={entitlements[provider.id]}
                  entitlementError={entitlementErrors[provider.id]}
                />
              )
            }

            return (
              <div key={group.group} data-testid={`provider-group-${group.group}`}>
                {/* Company group header — only rendered here, when ≥2 variants
                    are configured (FIX-2). The per-group "Add another…"
                    control is gone (FIX-1). */}
                <div className="flex items-center gap-[var(--space-2)] mb-[var(--space-1)]">
                  {group.logoSlug ? (
                    <BrandIcon
                      slug={group.logoSlug}
                      size={18}
                      decorative
                    />
                  ) : (
                    <Globe size={18} className="text-[var(--color-muted)]" aria-hidden="true" />
                  )}
                  <span
                    className="text-[length:var(--type-utility-xs-size)] font-semibold text-[var(--color-secondary)] uppercase tracking-wide"
                    data-testid={`group-header-${group.group}`}
                  >
                    {group.group}
                  </span>
                </div>

                <div className="space-y-[var(--space-1)]">
                  {group.items.map(({ provider, entry }) => (
                    <ProviderRow
                      key={provider.id}
                      provider={provider}
                      entry={entry}
                      title={entry ? catalogVariantTitle(entry) : displayName(provider, provider.id)}
                      showIcon={false}
                      onConfigure={() => openConfigureSheet(provider)}
                      onSignIn={() => openSignInDialog(provider.id, entry ? catalogVariantTitle(entry) : displayName(provider, provider.id))}
                      onManage={() => handleManage(provider, entry ? catalogVariantTitle(entry) : displayName(provider, provider.id))}
                      signingIn={signInOpen && signInTarget?.id === provider.id}
                      testValidation={testValidation[provider.id]}
                      isDefault={defaultModel?.provider === provider.id}
                      onSetAsDefault={canBeDefault(provider) ? () => openSetAsDefault(provider) : undefined}
                      onCheckEntitlement={isEntitlementEligible(provider) ? () => handleCheckEntitlement(provider.id) : undefined}
                      checkingEntitlement={checkingEntitlement[provider.id]}
                      entitlement={entitlements[provider.id]}
                      entitlementError={entitlementErrors[provider.id]}
                    />
                  ))}
                </div>
              </div>
            )
          })}

          {/* Trademark disclaimer whenever brand marks are shown */}
          <BrandDisclaimer className="mt-[var(--space-2)]" />
        </div>
      ) : (
        /* ── Empty state (FIX-3) — no default-visible roster; a compact
             message + one primary "Connect a provider" CTA. ── */
        <Card
          className="border-dashed px-[var(--space-3)] py-[var(--space-5)] text-center space-y-[var(--space-2-5)]"
          data-testid="providers-empty-state"
        >
          <p className="text-[length:var(--type-body-compact-size)] text-[var(--color-muted)]">No providers configured yet.</p>
          <Button
            variant={primaryVariant}
            onClick={openPicker}
            className="gap-[var(--space-1)]"
            data-testid="connect-provider-btn"
          >
            <Plus size={13} weight="bold" /> Connect a provider
          </Button>
        </Card>
      )}

      {/* Provider picker Sheet (FIX-3) — the sheet is Settings' own container;
          its contents are the ONE shared picker (ADR-068 FR-021). */}
      <Sheet open={pickerOpen} onOpenChange={setPickerOpen}>
        <SheetContent
          side="right"
          widthClass="w-[90vw] sm:max-w-lg"
          className="flex h-full flex-col p-0"
          data-testid="provider-picker-sheet"
          onOpenAutoFocus={pickerFocus.onOpenAutoFocus} onCloseAutoFocus={pickerFocus.onCloseAutoFocus}
        >
          <SheetHeader className="px-[var(--space-4)] pr-[var(--space-7)]">
            <SheetTitle>Connect a provider</SheetTitle>
          </SheetHeader>
          <SheetDescription className="px-[var(--space-4)] pt-[var(--space-2)]">
            Pick the provider whose key or account you want to use.
          </SheetDescription>
          <div className="flex-1 overflow-y-auto px-[var(--space-4)] py-[var(--space-3)]">
            <ProviderPicker
              data-testid="settings-provider-picker"
              catalog={catalogDoc}
              configured={providers}
              status={catalogLoading ? 'loading' : catalogError ? 'error' : 'ready'}
              onRetry={() => { void refetchCatalog() }}
              onSelect={handlePickerSelect}
              onProviderConfirm={handleProviderConfirm}
              onSignIn={handlePickerSignIn}
              autoFocus={false}
              // D-9 id3: the Settings picker opens with its groups collapsed.
              recentStartsCollapsed
            />
            {/* FR-014: brand marks are rendered above, so the disclaimer rides
                with them. */}
            <BrandDisclaimer className="mt-[var(--space-3)]" />
          </div>
        </SheetContent>
      </Sheet>

      {/* Provider config/connect Sheet */}
      <ProviderConfigSheet
        target={sheetTarget}
        open={sheetOpen}
        onOpenChange={(o) => {
          setSheetOpen(o)
          if (!o) {
            // Clean up on close — same draft key the Sheet reads
            // from (sheetDraftKey), so the banner never survives under a
            // stale key (BUG #2: the mutation's onSuccess/onError above
            // clear state by `draftKey`, not by whichever literal id the PUT
            // submitted, which can diverge from the draft key on alias
            // storage).
            if (sheetTarget) {
              setSaveValidation((prev) => ({ ...prev, [sheetDraftKey(sheetTarget)]: undefined }))
            }
          }
        }}
        apiKeys={apiKeys}
        setApiKeys={setApiKeys}
        awsRegions={awsRegions}
        setAwsRegions={setAwsRegions}
        showKey={showKey}
        setShowKey={setShowKey}
        keySaved={keySaved}
        setKeySaved={setKeySaved}
        draftModels={draftModels}
        setDraftModels={setDraftModels}
        newModel={newModel}
        setNewModel={setNewModel}
        saveValidation={saveValidation}
        setSaveValidation={setSaveValidation}
        isSaving={isSaving}
        requestChange={requestChange}
        testing={testing}
        handleTest={handleTest}
        onRemove={(provider) => setRemoveTarget(provider)}
        obscuredByDialog={stepUp.open}
        handedOpenerRef={configOpenerRef}
      />

      {removeTarget && (
        <RemoveProviderDialog
          open
          onOpenChange={(open) => { if (!open) setRemoveTarget(null) }}
          provider={removeTarget}
          displayName={(() => {
            const entry = catalogEntryById(catalog, removeTarget.id)
            return entry
              ? catalogLabel(entry, removeTarget.region)
              : displayName(removeTarget, removeTarget.id)
          })()}
          otherProviders={providers.filter((p) => p.id !== removeTarget.id)}
          catalog={catalogDoc}
          defaultModel={defaultModel}
          defaultModelState={defaultModelLoading ? 'loading' : defaultModelError ? 'error' : 'ready'}
          isRemoving={isRemoving}
          onConfirm={(newDefault) => removeProvider({ id: removeTarget.id, newDefault })}
        />
      )}

      {stepUp.dialogs}
      {ownBar}
      {imageModel.ownBar}

      {signInTarget && (
        <SignInDialog
          open={signInOpen}
          onOpenChange={(o) => {
            setSignInOpen(o)
            if (!o) setSignInTarget(null)
          }}
          providerId={signInTarget.id}
          providerLabel={signInTarget.label}
          onSignedIn={() => {
            refreshProviders()
          }}
        />
      )}

      {manageTarget && (
        <ManageSignInDialog
          open
          onOpenChange={(o) => { if (!o) setManageTarget(null) }}
          providerLabel={manageTarget.label}
          accountLabel={manageTarget.accountLabel}
          onSignOut={() => doSignOut(manageTarget.id)}
          signingOut={isSigningOut}
        />
      )}
    </div>
  )
}

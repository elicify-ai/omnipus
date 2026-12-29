// @omnipus/ui — app-independent Sovereign Deep foundations and controls.
// Domain widgets, stores, and application shells are intentionally private.
import './styles/library.css'
export { tokens, resolvedTokens } from './design-system/tokens'
export type { TokenId } from './design-system/tokens'
export { statusContract } from './design-system/status'
export type { StatusPresentation } from './design-system/status'
export { cn } from './lib/utils'

export { Accordion, AccordionItem, AccordionTrigger, AccordionContent } from './components/ui/accordion'
export { AgentIcon } from './components/ui/agent-icon'
export type { AgentIconProps } from './components/ui/agent-icon'
export { Avatar, AvatarImage, AvatarFallback } from './components/ui/avatar'
export { AvatarStack } from './components/ui/avatar-stack'
export { Badge, badgeVariants } from './components/ui/badge'
export type { BadgeProps } from './components/ui/badge'
export { Button, buttonVariants } from './components/ui/button'
export type { ButtonProps } from './components/ui/button'
export { IconButton } from './components/ui/icon-button'
export type { IconButtonProps } from './components/ui/icon-button'
export { Calendar } from './components/ui/calendar'
export type { CalendarProps } from './components/ui/calendar'
export { Card, CardHeader, CardFooter, CardTitle, CardDescription, CardContent, cardVariants } from './components/ui/card'
export type { CardProps } from './components/ui/card'
export { Checkbox } from './components/ui/checkbox'
export { Command, CommandInput, CommandList, CommandEmpty, CommandGroup, CommandItem, CommandSeparator } from './components/ui/command'
export { ConfirmDialog } from './components/ui/confirm-dialog'
export type { ConfirmDialogProps } from './components/ui/confirm-dialog'
export { DatePicker } from './components/ui/date-picker'
export type { DatePickerProps } from './components/ui/date-picker'
export { DateTimePicker } from './components/ui/date-time-picker'
export type { DateTimePickerProps } from './components/ui/date-time-picker'
export { Dialog, DialogPortal, DialogOverlay, DialogTrigger, DialogClose, DialogContent, DialogHeader, DialogFooter, DialogTitle, DialogDescription } from './components/ui/dialog'
export { DisclosureRow } from './components/ui/disclosure-row'
export type { DisclosureRowProps } from './components/ui/disclosure-row'
export { DropdownMenu, DropdownMenuTrigger, DropdownMenuContent, DropdownMenuItem, DropdownMenuCheckboxItem, DropdownMenuRadioItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuShortcut, DropdownMenuGroup, DropdownMenuPortal, DropdownMenuSub, DropdownMenuSubContent, DropdownMenuSubTrigger, DropdownMenuRadioGroup } from './components/ui/dropdown-menu'
export { WordBoundaryText } from './components/ui/word-boundary-text'
export type { WordBoundaryTextProps } from './components/ui/word-boundary-text'
export { FilterMenu } from './components/ui/filter-menu'
export type { FilterMenuProps, FilterMenuOption } from './components/ui/filter-menu'
export { ViewSwitch } from './components/ui/view-switch'
export type { ViewSwitchProps, ViewSwitchOption } from './components/ui/view-switch'
export { Input } from './components/ui/input'
export { Label } from './components/ui/label'
export { Popover, PopoverTrigger, PopoverContent, PopoverAnchor } from './components/ui/popover'
export { Progress } from './components/ui/progress'
export { RadioGroup, RadioGroupItem } from './components/ui/radio-group'
export type { RadioGroupProps, RadioGroupItemProps } from './components/ui/radio-group'
export { SegmentedControl, SegmentedControlItem } from './components/ui/segmented-control'
export type { SegmentedControlProps, SegmentedControlItemProps } from './components/ui/segmented-control'
export { Select, SelectGroup, SelectValue, SelectTrigger, SelectContent, SelectLabel, SelectItem, SelectSeparator, SelectScrollUpButton, SelectScrollDownButton, selectTriggerVariants } from './components/ui/select'
export type { SelectTriggerProps } from './components/ui/select'
export {
  ResizeSeparator,
  type ResizeSeparatorProps,
  type ResizeSeparatorSource,
} from './components/ui/resize-separator'
export { Separator } from './components/ui/separator'
export { Sheet, SheetPortal, SheetOverlay, SheetTrigger, SheetClose, SheetContent, SheetHeader, SheetFooter, SheetTitle, SheetDescription } from './components/ui/sheet'
export { Slider } from './components/ui/slider'
export type { SliderProps } from './components/ui/slider'
export { SmartSelect } from './components/ui/smart-select'
export { Switch } from './components/ui/switch'
export { TextToggle } from './components/ui/text-toggle'
export type { TextToggleProps } from './components/ui/text-toggle'
export { Table, TableHeader, TableBody, TableRow, TableHead, TableCell } from './components/ui/table'
export { Tabs, TabsList, TabsTrigger, TabsContent } from './components/ui/tabs'
export { Textarea } from './components/ui/textarea'
export { TooltipProvider, Tooltip, TooltipTrigger, TooltipContent } from './components/ui/tooltip'
export { Field } from './components/ui/field'
export type { FieldProps, FieldControlProps } from './components/ui/field'
export { Skeleton } from './components/ui/skeleton'
export type { SkeletonProps } from './components/ui/skeleton'
export { CollectionState } from './components/ui/collection-state'
export type { CollectionStatus, CollectionStateProps } from './components/ui/collection-state'
export { JobStatus } from './components/ui/job-status'
export type { JobState, JobStatusProps } from './components/ui/job-status'
export { RunningIndicator } from './components/ui/RunningIndicator'
export type { RunningIndicatorProps } from './components/ui/RunningIndicator'
export { ErrorState } from './components/ui/error-state'
export type { ErrorStateProps } from './components/ui/error-state'
export { QueryErrorState } from './components/ui/query-error-state'
export type { QueryErrorStateProps } from './components/ui/query-error-state'
export type { AvatarImageProps } from './components/ui/avatar'
export type { AvatarStackItem, AvatarStackProps } from './components/ui/avatar-stack'
export type { TableProps } from './components/ui/table'
export type { ProgressProps } from './components/ui/progress'
export { useLoadingVisibility } from './design-system/use-loading-visibility'
export {
  ZoomPill,
  ZoomableMediaSurface,
  clampZoomScale,
  effectiveMinScale,
  computeFittedScale,
  computeOpeningScale,
  resolveSvgIntrinsicSize,
  useZoomableViewKeyboard,
  useZoomableMedia,
  ZOOMABLE_VIEW_MIN_SCALE,
  ZOOMABLE_VIEW_MAX_SCALE,
  ZOOMABLE_VIEW_LABEL_FLOOR_PX,
} from './components/ui/zoomable-view'
export type {
  ZoomPillProps,
  ZoomableSize,
  OpeningScaleParams,
  ZoomableViewKeyboardHandlers,
  ZoomableMediaController,
  UseZoomableMediaOptions,
  ZoomableMediaSurfaceProps,
} from './components/ui/zoomable-view'
export { SearchField, SearchToolbar } from './components/ui/search-field'
export type { SearchFieldProps, SearchToolbarProps } from './components/ui/search-field'
export { ListGroup } from './components/ui/list-group'
export type { ListGroupProps } from './components/ui/list-group'
export { PageHeader } from './components/ui/page-header'
export type { PageHeaderProps } from './components/ui/page-header'
export { Empty, EmptyHeader, EmptyMedia, EmptyTitle, EmptyDescription, EmptyContent } from './components/ui/empty'
export type { EmptyMediaProps } from './components/ui/empty'
export { Callout, CalloutTitle, CalloutDescription, CalloutActions, calloutVariants } from './components/ui/callout'
export type { CalloutProps } from './components/ui/callout'
export { Spinner } from './components/ui/spinner'
export type { SpinnerProps } from './components/ui/spinner'
export { CLICK_RING_LIFETIME_MS, ClickRing } from './components/ui/click-ring'
export type { ClickRingProps } from './components/ui/click-ring'
export { Stepper } from './components/ui/stepper'
export type { StepperProps } from './components/ui/stepper'
export { CopyButton, COPY_FEEDBACK_MS } from './components/ui/copy-button'
export type { CopyButtonProps } from './components/ui/copy-button'

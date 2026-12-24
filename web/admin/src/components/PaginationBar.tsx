import { Icon } from './Icon'

type PaginationBarProps = {
  summary: string
  hasPrev?: boolean
  hasNext?: boolean
  disabled?: boolean
  onPrev?: () => void
  onNext?: () => void
}

export function PaginationBar({
  summary,
  hasPrev = false,
  hasNext = false,
  disabled = false,
  onPrev,
  onNext,
}: PaginationBarProps) {
  const showControls = Boolean(onPrev || onNext) && (hasPrev || hasNext)
  return (
    <div className="ui-table-foot">
      <span>{summary}</span>
      {showControls && (
        <div className="row-actions">
          <button
            className="button secondary"
            type="button"
            disabled={disabled || !hasPrev}
            onClick={onPrev}
          >
            <Icon name="chevron_left" size={16} />
            <span>上一页</span>
          </button>
          <button
            className="button secondary"
            type="button"
            disabled={disabled || !hasNext}
            onClick={onNext}
          >
            <span>下一页</span>
            <Icon name="chevron_right" size={16} />
          </button>
        </div>
      )}
    </div>
  )
}

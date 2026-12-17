export function RowTrigger({ label, onClick }: { label: string; onClick: () => void }) {
  return (
    <button
      type="button"
      className="row-trigger mono table-cell-wrap"
      onClick={(event) => {
        event.stopPropagation()
        if (window.getSelection()?.toString()) return
        onClick()
      }}
    >
      {label}
    </button>
  )
}

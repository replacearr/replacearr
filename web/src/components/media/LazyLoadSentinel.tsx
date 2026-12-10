import React from 'react';

interface LazyLoadSentinelProps {
  visibleCount: number;
  totalCount: number;
  remainingCount: number;
  hasMore: boolean;
  sentinelRef: (node: HTMLDivElement | null) => void;
  onLoadMore: () => void;
  itemLabel?: string;
}

export const LazyLoadSentinel: React.FC<LazyLoadSentinelProps> = ({
  visibleCount,
  totalCount,
  remainingCount,
  hasMore,
  sentinelRef,
  onLoadMore,
  itemLabel = 'items',
}) => {
  if (!hasMore) return null;

  return (
    <div
      ref={sentinelRef}
      className="flex flex-col sm:flex-row items-center justify-center gap-3 py-4 text-xs text-slate-400"
    >
      <span>
        Showing {visibleCount} of {totalCount} {itemLabel}
      </span>
      <button
        type="button"
        onClick={onLoadMore}
        className="px-3 py-1.5 rounded-lg bg-slate-900 hover:bg-slate-800 border border-slate-700 text-slate-200 font-medium transition"
      >
        Load more ({remainingCount} remaining)
      </button>
    </div>
  );
};

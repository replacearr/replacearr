import { useCallback, useEffect, useRef, useState } from 'react';

export interface UseLazySliceOptions {
  initialCount?: number;
  batchSize?: number;
  rootMargin?: string;
}

export interface UseLazySliceResult {
  visibleCount: number;
  hasMore: boolean;
  remainingCount: number;
  loadMore: () => void;
  sentinelRef: (node: HTMLDivElement | null) => void;
}

const DEFAULT_INITIAL_COUNT = 36;
const DEFAULT_BATCH_SIZE = 36;
const DEFAULT_ROOT_MARGIN = '400px 0px';

/**
 * Progressively reveals items in a large list/grid as the user scrolls near
 * the bottom sentinel, preventing thousands of cards and image requests from
 * mounting simultaneously.
 */
export function useLazySlice(
  totalCount: number,
  resetKey: string | number,
  options: UseLazySliceOptions = {}
): UseLazySliceResult {
  const initialCount = options.initialCount ?? DEFAULT_INITIAL_COUNT;
  const batchSize = options.batchSize ?? DEFAULT_BATCH_SIZE;
  const rootMargin = options.rootMargin ?? DEFAULT_ROOT_MARGIN;

  const [visibleCount, setVisibleCount] = useState(() =>
    Math.min(initialCount, totalCount)
  );
  const [sentinelNode, setSentinelNode] = useState<HTMLDivElement | null>(null);
  const observerRef = useRef<IntersectionObserver | null>(null);

  // Reset visible window when the filter/category changes.
  useEffect(() => {
    setVisibleCount(Math.min(initialCount, totalCount));
  }, [resetKey, initialCount]);

  // Clamp or initialize when totalCount grows from 0 (e.g. initial async fetch)
  // or shrinks below the current visibleCount.
  useEffect(() => {
    setVisibleCount((prev) => {
      if (totalCount === 0) return 0;
      if (prev === 0) return Math.min(initialCount, totalCount);
      return Math.min(prev, totalCount);
    });
  }, [totalCount, initialCount]);

  const loadMore = useCallback(() => {
    setVisibleCount((prev) => Math.min(prev + batchSize, totalCount));
  }, [batchSize, totalCount]);

  const hasMore = visibleCount < totalCount;
  const remainingCount = Math.max(0, totalCount - visibleCount);

  useEffect(() => {
    if (!hasMore || !sentinelNode) return;
    if (typeof IntersectionObserver === 'undefined') return;

    observerRef.current?.disconnect();
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          loadMore();
        }
      },
      { rootMargin }
    );
    observer.observe(sentinelNode);
    observerRef.current = observer;

    return () => {
      observer.disconnect();
      observerRef.current = null;
    };
  }, [hasMore, sentinelNode, loadMore, rootMargin]);

  return {
    visibleCount,
    hasMore,
    remainingCount,
    loadMore,
    sentinelRef: setSentinelNode,
  };
}

// @vitest-environment jsdom
import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest';
import { renderHook, act } from '@testing-library/react';
import { useLazySlice } from './useLazySlice';

describe('useLazySlice', () => {
  let observeCallback: IntersectionObserverCallback | null = null;
  let disconnectSpy: ReturnType<typeof vi.fn<() => void>>;
  let observeSpy: ReturnType<typeof vi.fn<(target: Element) => void>>;

  beforeEach(() => {
    observeCallback = null;
    disconnectSpy = vi.fn<() => void>();
    observeSpy = vi.fn<(target: Element) => void>();

    class MockIntersectionObserver implements IntersectionObserver {
      readonly root = null;
      readonly rootMargin = '';
      readonly scrollMargin = '';
      readonly thresholds = [];
      constructor(cb: IntersectionObserverCallback) {
        observeCallback = cb;
      }
      observe = observeSpy;
      unobserve = vi.fn<(target: Element) => void>();
      disconnect = disconnectSpy;
      takeRecords = () => [];
    }

    vi.stubGlobal('IntersectionObserver', MockIntersectionObserver);
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('starts with initialCount and loads more in batches', () => {
    const { result } = renderHook(() =>
      useLazySlice(100, '', { initialCount: 20, batchSize: 15 })
    );

    expect(result.current.visibleCount).toBe(20);
    expect(result.current.hasMore).toBe(true);
    expect(result.current.remainingCount).toBe(80);

    act(() => {
      result.current.loadMore();
    });
    expect(result.current.visibleCount).toBe(35);
    expect(result.current.remainingCount).toBe(65);
  });

  it('loads more when sentinel intersects', () => {
    const { result } = renderHook(() =>
      useLazySlice(50, '', { initialCount: 20, batchSize: 20 })
    );

    const sentinel = document.createElement('div');
    act(() => {
      result.current.sentinelRef(sentinel);
    });
    expect(observeSpy).toHaveBeenCalledWith(sentinel);

    act(() => {
      observeCallback?.(
        [{ isIntersecting: true } as IntersectionObserverEntry],
        {} as IntersectionObserver
      );
    });
    expect(result.current.visibleCount).toBe(40);
    expect(result.current.hasMore).toBe(true);

    act(() => {
      observeCallback?.(
        [{ isIntersecting: true } as IntersectionObserverEntry],
        {} as IntersectionObserver
      );
    });
    expect(result.current.visibleCount).toBe(50);
    expect(result.current.hasMore).toBe(false);
  });

  it('resets visibleCount when resetKey changes', () => {
    const { result, rerender } = renderHook(
      ({ total, key }) => useLazySlice(total, key, { initialCount: 10, batchSize: 10 }),
      { initialProps: { total: 50, key: '' } }
    );

    act(() => {
      result.current.loadMore();
    });
    expect(result.current.visibleCount).toBe(20);

    rerender({ total: 30, key: 'matrix' });
    expect(result.current.visibleCount).toBe(10);
  });

  it('initializes visibleCount when totalCount arrives asynchronously', () => {
    const { result, rerender } = renderHook(
      ({ total }) => useLazySlice(total, '', { initialCount: 12, batchSize: 12 }),
      { initialProps: { total: 0 } }
    );

    expect(result.current.visibleCount).toBe(0);
    expect(result.current.hasMore).toBe(false);

    rerender({ total: 40 });
    expect(result.current.visibleCount).toBe(12);
    expect(result.current.hasMore).toBe(true);
  });
});

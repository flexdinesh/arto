async function traffic() {
  const response = await fetch("/traffic", { cache: "no-store" });
  return response.json();
}

// Heap is a sampled main-document estimate. Worker allocations and process
// memory are outside performance.memory's scope.
function sampleHeap() {
  let peak = performance.memory?.usedJSHeapSize;
  let frame;
  const takeSample = () => {
    peak = Math.max(peak, performance.memory.usedJSHeapSize);
    frame = requestAnimationFrame(takeSample);
  };
  if (peak !== undefined) frame = requestAnimationFrame(takeSample);
  return () => {
    if (peak === undefined) return undefined;
    cancelAnimationFrame(frame);
    return Math.max(peak, performance.memory.usedJSHeapSize);
  };
}

const finishOpenHeap = sampleHeap();

export async function beginMeasurement() {
  const totals = await traffic();
  return { totals, start: performance.now(), finishHeap: sampleHeap() };
}

export async function measure(label, root, before, caps, maxNodes) {
  const elapsed = performance.now() - (before?.start ?? 0);
  const heap = (before?.finishHeap ?? finishOpenHeap)();
  const nodes = root.querySelectorAll("*").length;
  const totals = await traffic();
  if (nodes > maxNodes) throw new Error(`${label} DOM budget: ${nodes} > ${maxNodes}`);
  const paths = Object.entries(caps).map(([name, [maxRequests, maxBytes]]) => {
    const [previousRequests, previousBytes] = before?.totals[name] ?? [0, 0];
    const [requests, bytes] = [totals[name][0] - previousRequests, totals[name][1] - previousBytes];
    if (requests > maxRequests || bytes > maxBytes) {
      throw new Error(`${label} ${name} budget: ${requests} requests/${bytes} B > ${maxRequests}/${maxBytes}`);
    }
    return `${name} ${requests} req/${bytes} B`;
  });
  return `${label}: ${paths.join(", ")}, ${nodes} elements, ${elapsed.toFixed(1)} ms, ${heap ?? "unknown"} B peak sampled document JS heap`;
}

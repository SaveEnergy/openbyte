// Alternate the first protocol each round, keeping transfers strictly serial.
export function* comparisonOrder(runs) {
  for (let run = 1; run <= runs; run++) {
    for (const protocol of run % 2 ? ["http/1.1", "h2"] : ["h2", "http/1.1"]) {
      yield { run, protocol };
    }
  }
}

export function validateSample(sample, expectedProtocol) {
  if (expectedProtocol && sample.protocol !== expectedProtocol) {
    throw new Error(`Expected ${expectedProtocol}, observed ${sample.protocol || "unknown"}`);
  }
  for (const metric of ["downloadMbps", "uploadMbps"]) {
    if (!Number.isFinite(sample[metric]) || sample[metric] <= 0) {
      throw new Error(`Invalid ${metric}: ${sample[metric]}`);
    }
  }
  return sample;
}

export function summarize(rows, metric) {
  if (!rows.length) throw new Error("No measurements");
  const values = rows.map((row) => row[metric]).sort((a, b) => a - b);
  const mid = Math.floor(values.length / 2);
  const median = values.length % 2 ? values[mid] : (values[mid - 1] + values[mid]) / 2;
  return { runs: values.length, median, min: values[0], max: values.at(-1) };
}

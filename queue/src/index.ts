import crypto from "node:crypto";
import express, { type Request, type Response, type NextFunction } from "express";
import { Job, Queue, QueueEvents, UnrecoverableError, Worker } from "bullmq";
import { Redis } from "ioredis";

const apiKey = process.env.EXECUTION_SERVICE_API_KEY?.trim() ?? "";
if (!apiKey) {
  console.error("EXECUTION_SERVICE_API_KEY is required");
  process.exit(1);
}

const goBaseUrl = (process.env.GO_ENGINE_URL?.trim() || "http://127.0.0.1:3001").replace(/\/+$/, "");
const listenHost = process.env.LISTEN_HOST?.trim() || "127.0.0.1";
const listenPort = Number(process.env.LISTEN_PORT || process.env.PORT || 3000);
const redisUrl = process.env.REDIS_URL?.trim() || "redis://127.0.0.1:6379";
const syncThreshold = Number(process.env.QUEUE_SYNC_THRESHOLD || 100);
const syncWaitMs = Number(process.env.QUEUE_SYNC_WAIT_MS || 25_000);
const healthSyncIntervalMs = Number(process.env.HEALTH_SYNC_INTERVAL_MS || 60_000);
const queueName = "grovix-code-exec";

type Lane = "exam-submit" | "exam-run" | "lms-practice" | "visualizer";

const LANE_PRIORITY: Record<Lane, number> = {
  "exam-submit": 1,
  "exam-run": 2,
  "lms-practice": 3,
  visualizer: 4,
};

export function resolveLanePriority(rawLane: unknown): { lane: Lane; priority: number } {
  const key = typeof rawLane === "string" ? rawLane.trim().toLowerCase() : "";
  if (key in LANE_PRIORITY) {
    const lane = key as Lane;
    return { lane, priority: LANE_PRIORITY[lane] };
  }
  return { lane: "lms-practice", priority: LANE_PRIORITY["lms-practice"] };
}

function keysMatch(provided: string | undefined): boolean {
  if (!provided) return false;
  const a = Buffer.from(provided);
  const b = Buffer.from(apiKey);
  if (a.length !== b.length) return false;
  return crypto.timingSafeEqual(a, b);
}

function requireAuth(req: Request, res: Response, next: NextFunction) {
  const provided = req.header("X-Internal-Api-Key");
  if (!keysMatch(provided)) {
    res.status(401).json({ error: "unauthorized" });
    return;
  }
  next();
}

interface ExecuteJobPayload {
  language: string;
  sourceCode: string;
  stdin?: string;
  stdins?: string[];
  timeoutMs?: number;
}

async function fetchGoMaxConcurrent(attempts = 20): Promise<number> {
  for (let attempt = 1; attempt <= attempts; attempt++) {
    try {
      const res = await fetch(`${goBaseUrl}/health/details`, {
        headers: { "X-Internal-Api-Key": apiKey },
        signal: AbortSignal.timeout(5000),
      });
      if (res.ok) {
        const body = (await res.json()) as { execution?: { maxConcurrent?: number } };
        const n = body?.execution?.maxConcurrent;
        if (typeof n === "number" && Number.isInteger(n) && n >= 1) {
          return n;
        }
      }
    } catch {
      // Wait for systemd Go binary startup
    }
    await new Promise((resolve) => setTimeout(resolve, 1000));
  }
  throw new Error("Could not read maxConcurrent from GO-Engine /health/details");
}

async function start() {
  const maxConcurrent = await fetchGoMaxConcurrent();
  console.log(`Synced BullMQ Worker concurrency = ${maxConcurrent} from GO-Engine /health/details`);

  const redisOptions = { maxRetriesPerRequest: null as null, enableReadyCheck: false };
  const connection = new Redis(redisUrl, redisOptions);
  const eventsConnection = new Redis(redisUrl, redisOptions);

  const queue = new Queue<ExecuteJobPayload>(queueName, { connection });
  const queueEvents = new QueueEvents(queueName, { connection: eventsConnection });
  await queueEvents.waitUntilReady();

  const worker = new Worker<ExecuteJobPayload>(
    queueName,
    async (job) => {
      const res = await fetch(`${goBaseUrl}/execute`, {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          "X-Internal-Api-Key": apiKey,
        },
        body: JSON.stringify(job.data),
        signal: AbortSignal.timeout(75_000),
      });

      if (res.status === 400 || res.status === 401 || res.status === 403 || res.status === 413) {
        const text = await res.text().catch(() => "");
        throw new UnrecoverableError(`GO-Engine rejected job (HTTP ${res.status}): ${text}`);
      }

      if (!res.ok) {
        const text = await res.text().catch(() => "");
        throw new Error(`GO-Engine transient failure (HTTP ${res.status}): ${text}`);
      }

      return await res.json();
    },
    {
      connection: new Redis(redisUrl, redisOptions),
      concurrency: maxConcurrent,
    },
  );

  worker.on("failed", (job, err) => {
    console.warn(`Job ${job?.id ?? "unknown"} failed: ${err.message}`);
  });

  // Periodically refresh concurrency from GO-Engine /health/details
  const refreshTimer = setInterval(() => {
    void fetchGoMaxConcurrent(1)
      .then((next) => {
        if (next !== worker.concurrency) {
          console.log(`Updating BullMQ Worker concurrency: ${worker.concurrency} -> ${next}`);
          worker.concurrency = next;
        }
      })
      .catch(() => {});
  }, healthSyncIntervalMs);
  refreshTimer.unref();

  let cachedCounts = { wait: 0, prioritized: 0, active: 0 };
  let cachedCountsAt = 0;

  async function getCounts() {
    const now = Date.now();
    if (now - cachedCountsAt > 300) {
      const counts = await queue.getJobCounts("wait", "prioritized", "active");
      cachedCounts = {
        wait: counts.wait ?? 0,
        prioritized: counts.prioritized ?? 0,
        active: counts.active ?? 0,
      };
      cachedCountsAt = now;
    }
    return cachedCounts;
  }

  const app = express();
  app.use(express.json({ limit: "2mb" }));

  app.get("/health", async (_req, res) => {
    try {
      const upstream = await fetch(`${goBaseUrl}/health`, { signal: AbortSignal.timeout(5000) });
      const body = (await upstream.json().catch(() => ({}))) as Record<string, unknown>;
      res.status(upstream.ok ? 200 : 503).json({
        ...body,
        queueReady: true,
        workerConcurrency: worker.concurrency,
      });
    } catch {
      res.status(503).json({ status: "degraded", queueReady: true, goEngineReachable: false });
    }
  });

  app.get("/health/details", requireAuth, async (_req, res) => {
    try {
      const [upstream, counts] = await Promise.all([
        fetch(`${goBaseUrl}/health/details`, {
          headers: { "X-Internal-Api-Key": apiKey },
          signal: AbortSignal.timeout(5000),
        }),
        getCounts(),
      ]);
      const body = (await upstream.json().catch(() => ({}))) as Record<string, unknown>;
      res.status(upstream.ok ? 200 : 503).json({
        ...body,
        queue: {
          counts,
          workerConcurrency: worker.concurrency,
        },
      });
    } catch {
      res.status(503).json({ status: "degraded", error: "GO-Engine unreachable" });
    }
  });

  app.post("/execute", requireAuth, async (req, res) => {
    const body = req.body as Record<string, unknown> | null;
    if (!body || typeof body !== "object") {
      res.status(400).json({ error: "Invalid JSON body" });
      return;
    }

    const language = typeof body.language === "string" ? body.language : "";
    const sourceCode = typeof body.sourceCode === "string" ? body.sourceCode : "";
    if (!language || !sourceCode) {
      res.status(400).json({ error: "language and sourceCode are required" });
      return;
    }

    if (body.stdins !== undefined) {
      if (!Array.isArray(body.stdins) || body.stdins.length > 50) {
        res.status(400).json({ error: "stdins must be an array of at most 50 strings" });
        return;
      }
    }

    const { lane, priority } = resolveLanePriority(req.header("X-Queue-Lane") ?? body.lane);
    const payload: ExecuteJobPayload = {
      language,
      sourceCode,
      ...(typeof body.stdin === "string" ? { stdin: body.stdin } : {}),
      ...(Array.isArray(body.stdins) ? { stdins: body.stdins as string[] } : {}),
      ...(typeof body.timeoutMs === "number" ? { timeoutMs: body.timeoutMs } : {}),
    };

    const counts = await getCounts();
    const depth = counts.wait + counts.prioritized + counts.active;

    const job = await queue.add(lane, payload, {
      priority,
      attempts: 4,
      backoff: { type: "exponential", delay: 1500 },
      removeOnComplete: { age: 300, count: 10_000 },
      removeOnFail: { age: 600, count: 5_000 },
    });

    const waitMode = (req.header("X-Queue-Wait") ?? "auto").trim().toLowerCase();
    if (waitMode === "async" || depth >= syncThreshold) {
      res.status(202).json({
        status: "queued",
        jobId: job.id,
        lane,
        queuePosition: depth + 1,
      });
      return;
    }

    try {
      const result = await job.waitUntilFinished(queueEvents, syncWaitMs);
      res.status(200).json(result);
    } catch (error) {
      const msg = error instanceof Error ? error.message : String(error);
      if (/timed out/i.test(msg)) {
        res.status(202).json({
          status: "queued",
          jobId: job.id,
          lane,
        });
        return;
      }
      if (/rejected job \(HTTP 4/i.test(msg)) {
        res.status(400).json({ error: msg });
        return;
      }
      res.status(503).json({ error: msg || "Execution failed" });
    }
  });

  app.get("/jobs/:jobId", requireAuth, async (req, res) => {
    const jobId = String(req.params.jobId ?? "").trim();
    if (!jobId) {
      res.status(400).json({ error: "jobId is required" });
      return;
    }

    const job = await Job.fromId(queue, jobId);
    if (!job) {
      res.status(404).json({ error: "job not found" });
      return;
    }

    const state = await job.getState();
    if (state === "completed") {
      res.status(200).json({ status: "completed", jobId, result: job.returnvalue });
      return;
    }
    if (state === "failed") {
      res.status(200).json({ status: "failed", jobId, error: job.failedReason });
      return;
    }
    res.status(200).json({
      status: state === "active" ? "active" : "queued",
      jobId,
    });
  });

  const server = app.listen(listenPort, listenHost, () => {
    console.log(`Queue gateway listening on http://${listenHost}:${listenPort}`);
  });

  const shutdown = async () => {
    clearInterval(refreshTimer);
    server.close();
    await worker.close();
    await queueEvents.close();
    await queue.close();
    connection.disconnect();
    eventsConnection.disconnect();
    process.exit(0);
  };

  process.on("SIGINT", () => void shutdown());
  process.on("SIGTERM", () => void shutdown());
}

start().catch((error) => {
  console.error("Queue gateway failed to start:", error);
  process.exit(1);
});

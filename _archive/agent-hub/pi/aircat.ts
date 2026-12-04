import { execFile } from "node:child_process";
import { createHash } from "node:crypto";
import { mkdir, mkdtemp, readFile, rename, rm, stat } from "node:fs/promises";
import { homedir } from "node:os";
import { join } from "node:path";
import { promisify } from "node:util";
import { getAgentDir, type ExtensionAPI, type McpServerConfig } from "@earendil-works/pi-coding-agent";

const run = promisify(execFile);
const entryType = "aircat-agent";
const reference = /^([a-z0-9]+(?:-[a-z0-9]+)*)@((?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*))$/;

type Selection = { registry: string; ref: string };
type Profile = { role: string; skills: string[]; servers: Record<string, McpServerConfig> };

function registryURL(value = process.env.AGENTHUB_URL || "http://127.0.0.1:8787"): string {
  const url = new URL(value);
  if (!["https:", "http:"].includes(url.protocol) || url.username || url.password || url.search || url.hash) {
    throw new Error("AGENTHUB_URL must be an HTTP(S) URL without credentials, query, or fragment");
  }
  return url.href.replace(/\/+$/, "");
}

function errorCode(error: unknown): string | undefined {
  return (error as NodeJS.ErrnoException)?.code;
}

async function aircat(registry: string, args: string[]): Promise<string> {
  const options = {
    env: { ...process.env, AGENTHUB_URL: registry },
    encoding: "utf8" as const,
    timeout: 35_000,
    maxBuffer: 8 * 1024 * 1024,
  };
  try {
    return (await run("aircat", args, options)).stdout;
  } catch (error) {
    if (errorCode(error) !== "ENOENT") throw error;
  }
  try {
    return (await run(join(homedir(), ".local", "bin", "aircat"), args, options)).stdout;
  } catch (error) {
    if (errorCode(error) !== "ENOENT") throw error;
    throw new Error("AirCat CLI was not found. Install aircat on your PATH.");
  }
}

async function readProfile(directory: string): Promise<Profile> {
  const piDir = join(directory, ".pi");
  const [role, mcp] = await Promise.all([
    readFile(join(piDir, "APPEND_SYSTEM.md"), "utf8"),
    readFile(join(piDir, "mcp.json"), "utf8"),
  ]);
  const skillsPath = join(piDir, "skills");
  const skills = await stat(skillsPath).then(info => info.isDirectory() ? [skillsPath] : [], error => {
    if (errorCode(error) !== "ENOENT") throw error;
    return [];
  });
  const servers = JSON.parse(mcp).mcpServers;
  return { role, skills, servers };
}

async function loadProfile({ registry, ref }: Selection): Promise<Profile> {
  const match = reference.exec(ref);
  if (!match || match[1].length > 64 || match[2].length > 32) {
    throw new Error("Use a pinned version, for example devboard-assistant@0.1.0");
  }
  const [, name, version] = match;
  const registryID = createHash("sha256").update(registry).digest("hex");
  const parent = join(getAgentDir(), "aircat", "packages", registryID, name);
  const directory = join(parent, version);
  try {
    return await readProfile(directory);
  } catch (error) {
    if (errorCode(error) !== "ENOENT") throw error;
  }
  if (registry !== registryURL()) {
    throw new Error(`Set AGENTHUB_URL to ${registry} to download this version`);
  }
  await mkdir(parent, { recursive: true, mode: 0o700 });
  const staging = await mkdtemp(join(parent, ".install-"));
  try {
    await aircat(registry, ["install-pi", name, version, staging]);
    try {
      await rename(staging, directory);
    } catch (error) {
      if (!["ENOTEMPTY", "EEXIST"].includes(errorCode(error) ?? "")) throw error;
    }
  } finally {
    await rm(staging, { recursive: true, force: true });
  }
  return readProfile(directory);
}

function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

export default function (pi: ExtensionAPI) {
  let profile: Profile | undefined;
  let activationError: string | undefined;

  pi.on("session_start", async (_event, ctx) => {
    const saved = ctx.sessionManager.getEntries().findLast(entry => entry.type === "custom" && entry.customType === entryType);
    if (saved?.type !== "custom") {
      ctx.ui.setStatus("aircat", undefined);
      return;
    }
    const selection = saved.data as Partial<Selection> | undefined;
    const registered: string[] = [];
    try {
      const { registry, ref } = selection ?? {};
      if (typeof registry !== "string" || typeof ref !== "string") {
        throw new Error("Invalid saved AirCat selection");
      }
      const selected = await loadProfile({ registry: registryURL(registry), ref });
      for (const [name, server] of Object.entries(selected.servers)) {
        pi.registerMcpServer(name, server);
        registered.push(name);
      }
      profile = selected;
      activationError = undefined;
      ctx.ui.setStatus("aircat", `AirCat · ${ref}`);
    } catch (error) {
      for (const name of registered) pi.unregisterMcpServer(name);
      activationError = `AirCat could not restore the assistant: ${errorMessage(error)}`;
      ctx.ui.setStatus("aircat", "AirCat · activation failed");
      ctx.ui.notify(activationError, "error");
    }
  });

  pi.on("resources_discover", () => profile ? { skillPaths: profile.skills } : undefined);

  pi.on("before_agent_start", event => {
    if (profile) event.systemPromptOptions.sections.aircat_agent = profile.role;
  });

  pi.on("input", (_event, ctx) => {
    if (!activationError) return;
    ctx.ui.notify(activationError, "error");
    return { action: "handled" };
  });

  pi.registerCommand("aircat", {
    description: "Select an AirCat Agent and start a new session in this directory",
    handler: async (args, ctx) => {
      try {
        const registry = registryURL();
        let ref = args.trim();
        if (!ref) {
          const listing: { name: string; version: string }[] = JSON.parse(await aircat(registry, ["list"]));
          const choices = listing.map(({ name, version }) => `${name}@${version}`);
          if (choices.length === 0) {
            ctx.ui.notify("AirCat has no published agents", "info");
            return;
          }
          const chosen = await ctx.ui.select("Choose an AirCat Agent version", choices);
          if (!chosen || !choices.includes(chosen)) return;
          ref = chosen;
        }

        // Download and validate before switching away from the current session.
        const selection: Selection = { registry, ref };
        await loadProfile(selection);
        await ctx.waitForIdle();
        await ctx.newSession({ setup: async session => { session.appendCustomEntry(entryType, selection); } });
      } catch (error) {
        ctx.ui.notify(`AirCat: ${errorMessage(error)}`, "error");
      }
    },
  });
}

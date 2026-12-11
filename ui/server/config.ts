// The BFF's configuration, read once from the environment at start.

export interface Config {
  port: number;
}

// ConfigError carries every problem found, so a bad deployment is fixed
// in one pass.
export class ConfigError extends Error {
  constructor(readonly problems: string[]) {
    super(`invalid configuration: ${problems.join("; ")}`);
    this.name = "ConfigError";
  }
}

const defaultPort = 3000;

export function loadConfig(env: Record<string, string | undefined>): Config {
  const problems: string[] = [];
  let port = defaultPort;
  const raw = env.PORT;
  if (raw !== undefined && raw !== "") {
    port = Number(raw);
    if (!Number.isInteger(port) || port < 1 || port > 65535) {
      problems.push(`PORT must be an integer between 1 and 65535, got "${raw}"`);
    }
  }
  if (problems.length > 0) {
    throw new ConfigError(problems);
  }
  return { port };
}

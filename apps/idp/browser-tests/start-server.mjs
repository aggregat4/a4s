// Builds and starts the OpenID Provider for the browser tests, with a new
// database and keys, and takes the emails it sends. Playwright runs this as its
// web server and stops it afterwards.
import { execFileSync, spawn } from "node:child_process";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";

const port = 8130;
const emailPort = 8131;
const idp = resolve(import.meta.dirname, "..");
const work = mkdtempSync(join(tmpdir(), "a4-idp-e2e."));
process.on("exit", () => rmSync(work, { recursive: true, force: true }));

for (const command of ["server", "createkey"]) {
  execFileSync("go", ["build", "-o", join(work, command), `./cmd/${command}`], { cwd: idp, stdio: "inherit" });
}
execFileSync(join(work, "createkey"), ["--private", "private.pem", "--public", "public.pem"], { cwd: work, stdio: "inherit" });
writeFileSync(
  join(work, "config.json"),
  JSON.stringify({
    databasefilename: "test",
    serverport: port,
    baseurl: `http://localhost:${port}`,
    privatekeypemfilename: "private.pem",
    publickeypemfilename: "public.pem",
    registeredclients: [{ id: "test", basicauthsecret: "test", redirecturis: ["http://localhost:9/callback"] }],
    cleanup: { unverifiedusermaxage: 24, cleanupinterval: 1 },
    jwt: { idtokenvalidityminutes: 5 },
    mock_email_demo_server_url: `http://localhost:${emailPort}`,
    // Required, but not used with a mock email server.
    smtp: { host: "localhost", port: 9, username: "test", password: "test", fromEmail: "idp@example.org", fromName: "Test", useTls: true },
    // Few enough numbers to try that the captcha is solved at once.
    altcha: { hmacKey: "browser-test-altcha-key", maxNumber: 1000, saltLength: 12 },
  }),
);

createServer((request, response) => {
  request.resume();
  response.end();
}).listen(emailPort, "localhost");

const server = spawn(join(work, "server"), ["--config", "config.json"], { cwd: work, stdio: "inherit" });
server.on("exit", (code) => process.exit(code ?? 1));
for (const signal of ["SIGINT", "SIGTERM"]) process.on(signal, () => server.kill("SIGTERM"));

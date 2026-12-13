// Playwright testleri için gerçek MC Rota ajanı (Go) süreçleri.
import { execFileSync, spawn, type ChildProcessWithoutNullStreams } from "node:child_process";
import { mkdtempSync, readFileSync } from "node:fs";
import { homedir, tmpdir } from "node:os";
import { join } from "node:path";

const root = new URL("../../", import.meta.url).pathname;
const env = Object.fromEntries(
  readFileSync(join(root, ".env"), "utf8")
    .split("\n")
    .filter((l) => l.includes("="))
    .map((l) => [l.slice(0, l.indexOf("=")), l.slice(l.indexOf("=") + 1)]),
);
const PATH = `${join(homedir(), "sdk/go/bin")}:${process.env.PATH}`;
const cache = process.env.MCROTA_TEST_CACHE ?? join(tmpdir(), "mcrota-test-cache");

let bin: string | null = null;
function binary() {
  if (!bin) {
    bin = join(mkdtempSync(join(tmpdir(), "mcrota-bin-")), "mcrota-agent");
    // Sitedeki indirilebilir uygulama gibi: backend ve site adresi derlemeye gömülür.
    const ldflags = `-X main.defaultBackend=${env.SUPABASE_URL} -X main.defaultAnonKey=${env.SUPABASE_ANON_KEY} -X main.defaultPanel=http://localhost:3100`;
    execFileSync("go", ["build", "-ldflags", ldflags, "-o", bin, "./cmd/mcrota-agent"], {
      cwd: join(root, "apps/agent"),
      env: { ...process.env, PATH },
    });
  }
  return bin;
}

export class Agent {
  private proc: ChildProcessWithoutNullStreams | null = null;
  lines: string[] = [];
  readonly dir = mkdtempSync(join(tmpdir(), "mcrota-agent-"));

  constructor(
    readonly name: string,
    private email: string,
    private password: string,
  ) {}

  private env() {
    return { ...process.env, PATH, MCROTA_DATA: this.dir, MCROTA_CACHE: cache, MCROTA_PASSWORD: this.password };
  }

  /**
   * Çift tıklamayla açılan uygulama modu: kurulum sitedeki "Bu bilgisayarı bağla" sayfasında yapılır.
   * Menü çubuğu simgesi kapalı: test kopyaları kullanıcının menü çubuğunda görünüp
   * yanlışlıkla "Çık" ile kapatılmasın (simge gerçek .app ölçümüyle doğrulanır).
   */
  async startApp(port: number) {
    this.proc = spawn(binary(), [], { env: { ...this.env(), MCROTA_NO_BROWSER: "1", MCROTA_NO_TRAY: "1", MCROTA_LOCAL_PORT: String(port) } });
    this.capture();
    return this.siteURL();
  }

  /** Uygulamanın tarayıcıda açacağı site adresi (MCROTA_NO_BROWSER ile çıktıya yazılır). */
  async siteURL(after = 0) {
    for (let i = 0; i < 100; i++) {
      for (const l of this.lines.slice(after)) {
        const m = /Tarayıcıda açılacak adres: (\S+)/.exec(l);
        if (m) return m[1];
      }
      await new Promise((r) => setTimeout(r, 100));
    }
    throw new Error(`${this.name} uygulaması açılmadı`);
  }

  private capture() {
    const onData = (b: Buffer) => {
      for (const l of b.toString().split("\n")) if (l) this.lines.push(l);
      if (process.env.E2E_VERBOSE) process.stdout.write(`[${this.name}] ${b}`);
    };
    this.proc!.stdout.on("data", onData);
    this.proc!.stderr.on("data", onData);
  }

  exited() {
    return !this.proc || this.proc.exitCode !== null || this.proc.signalCode !== null;
  }

  async stop() {
    const p = this.proc;
    if (!p || p.exitCode !== null) return;
    const exited = new Promise((r) => p.once("exit", r));
    p.kill("SIGINT");
    await Promise.race([exited, new Promise((r) => setTimeout(r, 120_000))]);
    if (p.exitCode === null) p.kill("SIGKILL");
  }
}

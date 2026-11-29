// 发布流程由 CI 和维护者共用。先按提交读取版本，再发布同一批 CI 产物。
// 本地运行 archive 会拉取 GitHub 上的原件，校验后按版本归档；绝不以重编文件覆盖旧版。
import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import {
  copyFileSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  renameSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { tmpdir } from "node:os";

process.chdir(fileURLToPath(new URL("../", import.meta.url)));
const run = (cmd, args) => execFileSync(cmd, args, { encoding: "utf8" }).trim();
const gh = (...args) => run("gh", args);
const sha256 = (file) =>
  createHash("sha256").update(readFileSync(file)).digest("hex");
const validTag = /^v\d+\.\d+\.\d+$/;
const checksumFile = "SHA256SUMS";

function packages(tag) {
  if (!validTag.test(tag)) throw new Error("版本应为 v主版本.次版本.补丁号");
  const names = [
    `Beatsprinter-${tag}-macOS-arm64.zip`,
    `Beatsprinter-${tag}-Windows-x64.exe`,
  ];
  // 0.1.0 至 0.1.7 的已发布清单只有两个文件。旧版本继续按原清单校验。
  if (!/^v0\.1\.[0-7]$/.test(tag)) names.push(`Beatsprinter-${tag}-Windows-arm64.exe`);
  return names;
}
function checksums(dir, names) {
  return names
    .map((name) => sha256(join(dir, name)) + "  " + name + "\n")
    .join("");
}
function verify(dir, tag) {
  const expected = readFileSync(join(dir, checksumFile), "utf8");
  if (checksums(dir, packages(tag)) !== expected)
    throw new Error(tag + " 安装包与校验清单不一致");
  return expected;
}
function archive(tag) {
  const names = packages(tag);
  const root = "dist/releases";
  mkdirSync(root, { recursive: true });
  const stage = mkdtempSync(join(root, ".download-"));
  try {
    gh(
      "release",
      "download",
      tag,
      "--dir",
      stage,
      ...[...names, checksumFile].flatMap((name) => ["--pattern", name]),
    );
    const downloaded = verify(stage, tag);
    const dest = join(root, tag);
    if (existsSync(dest)) {
      if (verify(dest, tag) !== downloaded)
        throw new Error("本地归档与远端不同，已保留原件：" + dest);
    } else {
      renameSync(stage, dest);
    }
    console.log("已核对本地归档 " + dest);
  } finally {
    rmSync(stage, { recursive: true, force: true });
  }
}
function publish(commit, artifacts) {
  if (!/^[a-f0-9]{40}$/.test(commit || "") || !artifacts)
    throw new Error("publish 需要完整提交 SHA 和 CI 产物目录");
  const config = run("git", ["show", commit + ":wails.yaml"]);
  const version = /^  version: (\d+\.\d+\.\d+)$/m.exec(config)?.[1];
  const tag = "v" + version;
  const names = packages(tag);
  const [mac, windows, windowsArm] = names;
  // 已发布的同一提交可安全重跑；同一版本号绝不移到另一个提交。
  const refs = run("git", [
    "ls-remote",
    "origin",
    "refs/tags/" + tag,
    "refs/tags/" + tag + "^{}",
  ]);
  if (refs && refs.split(/\s+/).at(-2) !== commit)
    throw new Error(tag + " 已用于另一个提交，请更新 wails.yaml 版本");
  if (
    refs &&
    !JSON.parse(gh("release", "view", tag, "--json", "isDraft")).isDraft
  ) {
    console.log("已发布 " + tag);
    return;
  }
  const dir = mkdtempSync(join(tmpdir(), "beatsprinter-release-"));
  try {
    copyFileSync(
      join(artifacts, "Beatsprinter-macOS-ARM64", "Beatsprinter-macOS.zip"),
      join(dir, mac),
    );
    copyFileSync(
      join(artifacts, "Beatsprinter-Windows-X64", "beatsprinter.exe"),
      join(dir, windows),
    );
    if (windowsArm) {
      copyFileSync(join(artifacts, "Beatsprinter-Windows-ARM64", "beatsprinter.exe"), join(dir, windowsArm));
    }
    writeFileSync(join(dir, checksumFile), checksums(dir, names));
    // 先准备草稿，所有安装包和校验清单上传完毕后才公开。中断时只恢复同一提交的草稿。
    const drafts = JSON.parse(
      gh(
        "api",
        "--paginate",
        "--slurp",
        "repos/{owner}/{repo}/releases?per_page=100",
      ),
    ).flat();
    const existing = drafts.find((release) => release.tag_name === tag);
    if (existing && (!existing.draft || existing.target_commitish !== commit))
      throw new Error("同名 Release 的状态或目标提交不匹配");
    if (!existing)
      gh(
        "release",
        "create",
        tag,
        "--draft",
        "--target",
        commit,
        "--title",
        "Beatsprinter " + tag,
        "--notes",
        "macOS Apple Silicon（ZIP）和 Windows x64 / ARM64（EXE）。下载后可使用 SHA256SUMS 校验。\n\nmacOS Apple Silicon (ZIP) and Windows x64 / ARM64 (EXE). Verify downloads with SHA256SUMS.\n\nCommit: " +
          commit,
      );
    gh(
      "release",
      "upload",
      tag,
      ...[...names, checksumFile].map((name) => join(dir, name)),
      "--clobber",
    );
    console.log(gh("release", "edit", tag, "--draft=false"));
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}
const [command, ...args] = process.argv.slice(2);
if (command === "publish") publish(...args);
else if (command === "archive") {
  const tags = args.length
    ? args
    : JSON.parse(
        gh(
          "api",
          "--paginate",
          "--slurp",
          "repos/{owner}/{repo}/releases?per_page=100",
        ),
      )
        .flat()
        .filter((r) => !r.draft && validTag.test(r.tag_name))
        .map((r) => r.tag_name);
  for (const tag of tags) archive(tag);
} else
  throw new Error(
    "用法：node scripts/release.mjs archive [v版本] 或 publish <提交SHA> <CI产物目录>",
  );

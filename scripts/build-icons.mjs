import { execFileSync } from "node:child_process";
import {
  copyFileSync,
  mkdtempSync,
  mkdirSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

// 发布工程师在 macOS 上从同一张透明 PNG 派生两端资源。普通开发和 Windows 构建直接使用仓库中的图标。
const assets = fileURLToPath(new URL("../build/", import.meta.url));
const scratch = mkdtempSync(join(tmpdir(), "beatsprinter-icons-"));
const set = join(scratch, "icon.iconset");
mkdirSync(set);
try {
  for (const edge of [16, 32, 128, 256, 512]) {
    for (const density of [1, 2]) {
      const px = String(edge * density);
      const target = join(
        set,
        "icon_" + edge + "x" + edge + (density === 2 ? "@2x" : "") + ".png",
      );
      execFileSync("sips", [
        "-z",
        px,
        px,
        join(assets, "appicon.png"),
        "--out",
        target,
      ]);
    }
  }
  execFileSync("iconutil", [
    "-c",
    "icns",
    set,
    "-o",
    join(assets, "darwin/iconfile.icns"),
  ]);
  // Finder 优先解析 Info.plist 中的 CFBundleIconName。用同一张原图生成
  // 名为 appicon 的 Apple 图标目录，使新版 macOS 和读取 ICNS 的旧系统显示同一品牌。
  const composer = join(scratch, "appicon.icon");
  const compiled = join(scratch, "compiled");
  mkdirSync(join(composer, "Assets"), { recursive: true });
  mkdirSync(compiled);
  copyFileSync(join(assets, "appicon.png"), join(composer, "Assets/appicon.png"));
  writeFileSync(join(composer, "icon.json"), JSON.stringify({
    fill: { solid: "srgb:1.00000,1.00000,1.00000,1.00000" },
    groups: [{ layers: [{ "image-name": "appicon.png", name: "Beatsprinter" }] }],
    "supported-platforms": { squares: "shared" },
  }));
  execFileSync("xcrun", [
    "actool", composer, "--compile", compiled, "--platform", "macosx",
    "--target-device", "mac", "--minimum-deployment-target", "12.0",
    "--app-icon", "appicon", "--output-partial-info-plist", join(scratch, "icons.plist"),
  ]);
  copyFileSync(join(compiled, "Assets.car"), join(assets, "darwin/Assets.car"));
  execFileSync("sips", [
    "-z",
    "128",
    "128",
    join(assets, "appicon.png"),
    "--out",
    join(assets, "../frontend/icon.png"),
  ]);
  // ICO 目录每个条目为 16 字节；256 像素用 0 编码。图像数据复用已缩放的 PNG。
  const edges = [16, 32, 128, 256];
  const directory = Buffer.alloc(6 + 16 * edges.length);
  directory.writeUInt16LE(1, 2);
  directory.writeUInt16LE(edges.length, 4);
  const blobs = [];
  let offset = directory.length;
  for (const [index, edge] of edges.entries()) {
    const data = readFileSync(join(set, "icon_" + edge + "x" + edge + ".png"));
    const pos = 6 + 16 * index;
    directory[pos] = directory[pos + 1] = edge % 256;
    directory.writeUInt16LE(1, pos + 4);
    directory.writeUInt16LE(32, pos + 6);
    directory.writeUInt32LE(data.length, pos + 8);
    directory.writeUInt32LE(offset, pos + 12);
    offset += data.length;
    blobs.push(data);
  }
  writeFileSync(
    join(assets, "windows/icon.ico"),
    Buffer.concat([directory, ...blobs]),
  );
} finally {
  rmSync(scratch, { recursive: true, force: true });
}

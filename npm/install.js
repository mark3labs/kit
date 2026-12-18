#!/usr/bin/env node

const { execSync, spawnSync } = require("child_process");
const fs = require("fs");
const path = require("path");
const https = require("https");
const { createWriteStream, mkdirSync, chmodSync, unlinkSync } = fs;

const REPO = "mark3labs/kit";
const BINARY = "kit";

// Get version from package.json
const packageJson = require("./package.json");
const VERSION = packageJson.version;

// Platform mapping
const PLATFORM_MAP = {
  darwin: "darwin",
  linux: "linux",
  win32: "windows",
};

// Arch mapping
const ARCH_MAP = {
  x64: "amd64",
  arm64: "arm64",
};

function getPlatform() {
  const platform = PLATFORM_MAP[process.platform];
  if (!platform) {
    throw new Error(`Unsupported platform: ${process.platform}`);
  }
  return platform;
}

function getArch() {
  const arch = ARCH_MAP[process.arch];
  if (!arch) {
    throw new Error(`Unsupported architecture: ${process.arch}`);
  }
  return arch;
}

function getExtension(platform) {
  return platform === "windows" ? "zip" : "tar.gz";
}

function getBinaryName(platform) {
  // Use different name to avoid conflict with JS wrapper on Unix
  return platform === "windows" ? `${BINARY}.exe` : `${BINARY}-bin`;
}

function download(url, dest) {
  return new Promise((resolve, reject) => {
    const follow = (url, redirects = 0) => {
      if (redirects > 10) {
        reject(new Error("Too many redirects"));
        return;
      }

      const req = https
        .get(url, { headers: { Connection: "close" } }, (response) => {
          if (response.statusCode >= 300 && response.statusCode < 400 && response.headers.location) {
            response.resume();
            follow(response.headers.location, redirects + 1);
            return;
          }

          if (response.statusCode !== 200) {
            response.resume();
            reject(new Error(`Failed to download: ${response.statusCode}`));
            return;
          }

          const file = createWriteStream(dest);
          response.pipe(file);
          file.on("finish", () => {
            file.close(() => resolve());
          });
          file.on("error", (err) => {
            try {
              unlinkSync(dest);
            } catch {}
            reject(err);
          });
          response.on("error", (err) => {
            file.destroy();
            try {
              unlinkSync(dest);
            } catch {}
            reject(err);
          });
        })
        .on("error", reject);

      req.setTimeout(60000, () => {
        req.destroy(new Error("Download timed out"));
      });
    };

    follow(url);
  });
}

function extract(archivePath, destDir, platform) {
  const result =
    platform === "windows"
      ? spawnSync("powershell", [
          "-Command",
          `Expand-Archive -Path "${archivePath}" -DestinationPath "${destDir}" -Force`,
        ])
      : spawnSync("tar", ["-xzf", archivePath, "-C", destDir]);

  if (result.error) {
    throw result.error;
  }
  if (result.status !== 0) {
    const stderr = result.stderr ? result.stderr.toString().trim() : "";
    throw new Error(`Extraction failed (exit ${result.status})${stderr ? `: ${stderr}` : ""}`);
  }
}

async function main() {
  const platform = getPlatform();
  const arch = getArch();
  const ext = getExtension(platform);
  const binaryName = getBinaryName(platform);

  const filename = `${BINARY}_${VERSION}_${platform}_${arch}.${ext}`;
  const url = `https://github.com/${REPO}/releases/download/v${VERSION}/${filename}`;

  const binDir = path.join(__dirname, "bin");
  const archivePath = path.join(__dirname, filename);
  const tempDir = path.join(binDir, ".tmp-extract");
  const binaryPath = path.join(binDir, binaryName);

  console.log(`Installing ${BINARY} v${VERSION} (${platform}/${arch})...`);
  console.log(`Downloading from ${url}...`);

  try {
    // Ensure bin and temp extraction directories exist
    mkdirSync(tempDir, { recursive: true });

    // Download archive
    await download(url, archivePath);

    // Extract to temp dir so we never overwrite the bin/kit JS wrapper script
    extract(archivePath, tempDir, platform);

    // Move binary (archive contains "kit", we want "kit-bin" on Unix)
    const extractedName = platform === "windows" ? `${BINARY}.exe` : BINARY;
    const extractedPath = path.join(tempDir, extractedName);
    if (!fs.existsSync(extractedPath)) {
      throw new Error(`Extracted binary not found at ${extractedPath}`);
    }
    fs.renameSync(extractedPath, binaryPath);

    // Make executable on Unix
    if (platform !== "windows") {
      chmodSync(binaryPath, 0o755);
    }

    // Clean up archive and temp extraction dir
    unlinkSync(archivePath);
    fs.rmSync(tempDir, { recursive: true, force: true });

    console.log(`Successfully installed ${BINARY} to ${binaryPath}`);
  } catch (err) {
    fs.rmSync(tempDir, { recursive: true, force: true });
    console.error(`Failed to install ${BINARY}: ${err.message}`);
    process.exit(1);
  }
}

main();

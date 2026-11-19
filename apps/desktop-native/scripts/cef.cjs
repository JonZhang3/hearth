const fs = require('node:fs');
const path = require('node:path');
const { createHash } = require('node:crypto');
const { spawnSync } = require('node:child_process');

const version = '156.0.28+g57389f0+chromium-156.0.8078.88';
const sha256 = '840d05646fc88d986c3ce9f8fe87e6388607239180fc3e14e221cefd05c12e87';
const distribution = `cef_binary_${version}_macosarm64_minimal`;
const frameworkName = 'Chromium Embedded Framework.framework';

function run(command, args) {
  const result = spawnSync(command, args, { stdio: 'inherit' });
  if (result.error) throw result.error;
  if (result.status !== 0) throw new Error(`${command} failed (${result.status})`);
}

// Embed the exact SDK used to build the Objective-C++ bridge. The Go
// executable loads the bridge at runtime so older systems can still start.
module.exports = function packageCEF(root, contents, identity, identifier) {
  if (process.platform !== 'darwin' || process.arch !== 'arm64') return;
  const cache = path.join(root, '.native', 'cef');
  const archive = path.join(cache, distribution + '.tar.bz2');
  const sdk = path.join(cache, distribution);
  const build = path.join(cache, 'build');
  const source = path.join(root, 'apps', 'desktop-native', 'internal', 'browser', 'cef');
  const framework = path.join(sdk, 'Release', frameworkName);
  fs.mkdirSync(cache, { recursive: true });
  if (!fs.existsSync(path.join(sdk, '.hearth-verified'))) {
    if (!fs.existsSync(archive)) {
      const temporary = archive + '.partial';
      run('curl', ['--fail', '--location', '--retry', '2', '--output', temporary,
        `https://cef-builds.spotifycdn.com/${encodeURIComponent(distribution)}.tar.bz2`]);
      fs.renameSync(temporary, archive);
    }
    if (createHash('sha256').update(fs.readFileSync(archive)).digest('hex') !== sha256) {
      throw new Error(`CEF checksum mismatch for ${archive}`);
    }
    run('tar', ['-xf', archive, '-C', cache]);
    fs.writeFileSync(path.join(sdk, '.hearth-verified'), sha256);
  }
  run('cmake', ['-S', source, '-B', build, `-DCEF_ROOT=${sdk}`, '-DCMAKE_BUILD_TYPE=Release',
    '-DCMAKE_OSX_ARCHITECTURES=arm64', '-DCMAKE_OSX_DEPLOYMENT_TARGET=13.0']);
  run('cmake', ['--build', build, '--parallel', '8']);
  const frameworks = path.join(contents, 'Frameworks');
  const packagedFramework = path.join(frameworks, frameworkName);
  fs.mkdirSync(frameworks, { recursive: true });
  run('/usr/bin/ditto', [framework, packagedFramework]);
  fs.copyFileSync(path.join(sdk, 'LICENSE.txt'), path.join(contents, 'Resources', 'CEF-LICENSE.txt'));
  const jitEntitlements = path.join(build, 'helper-jit.plist');
  fs.writeFileSync(jitEntitlements, '<?xml version="1.0"?><plist version="1.0"><dict><key>com.apple.security.cs.allow-jit</key><true/></dict></plist>');
  for (const [suffix, id] of [['', ''], [' (Alerts)', '.alerts'], [' (GPU)', '.gpu'], [' (Plugin)', '.plugin'], [' (Renderer)', '.renderer']]) {
    const name = 'hearth Helper' + suffix;
    const helper = path.join(frameworks, name + '.app');
    const helperContents = path.join(helper, 'Contents');
    const bin = path.join(helperContents, 'MacOS');
    fs.mkdirSync(bin, { recursive: true });
    fs.copyFileSync(path.join(build, 'hearth-cef-helper'), path.join(bin, name));
    fs.writeFileSync(path.join(helperContents, 'Info.plist'), `<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundleExecutable</key><string>${name}</string><key>CFBundleIdentifier</key><string>${identifier}.helper${id}</string><key>CFBundlePackageType</key><string>APPL</string><key>LSUIElement</key><true/><key>NSHighResolutionCapable</key><true/></dict></plist>`);
    // The explicit subprocess path uses the generic helper for all roles.
    const entitlements = !id || id === '.gpu' || id === '.renderer' ? ['--entitlements', jitEntitlements] : [];
    run('/usr/bin/codesign', ['--force', '--sign', identity, '--options', 'runtime', ...entitlements, helper]);
  }
  const bridge = path.join(frameworks, 'libhearth-cef.dylib');
  fs.copyFileSync(path.join(build, 'libhearth-cef.dylib'), bridge);
  run('/usr/bin/codesign', ['--force', '--sign', identity, bridge]);
  const libraries = path.join(packagedFramework, 'Libraries');
  for (const entry of fs.readdirSync(libraries, { withFileTypes: true })) {
    if (entry.isFile() && entry.name.endsWith('.dylib')) {
      run('/usr/bin/codesign', ['--force', '--sign', identity, path.join(libraries, entry.name)]);
    }
  }
  run('/usr/bin/codesign', ['--force', '--sign', identity, packagedFramework]);
};

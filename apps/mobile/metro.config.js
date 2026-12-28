const path = require('node:path');
const { getDefaultConfig, mergeConfig } = require('@react-native/metro-config');

// @sitka/ui is next to this directory, and pnpm keeps packages in the root.
module.exports = mergeConfig(getDefaultConfig(__dirname), {
  watchFolders: [path.resolve(__dirname, '../..')],
  resolver: { unstable_enableSymlinks: true, unstable_enablePackageExports: true },
});

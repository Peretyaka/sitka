import type { NextConfig } from 'next';

const config: NextConfig = {
  trailingSlash: true, // directories with index.html
  output: 'export', // plain files, served by the API
  transpilePackages: ['@sitka/ui'],
  typescript: { ignoreBuildErrors: true }, // `pnpm test` runs tsc
};
export default config;

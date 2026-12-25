import type { NextConfig } from 'next';

const config: NextConfig = {
  output: 'export', // plain files, served by the API
  transpilePackages: ['@sitka/ui'],
  typescript: { ignoreBuildErrors: true }, // `pnpm test` runs tsc
};
export default config;

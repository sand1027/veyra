/** @type {import('next').NextConfig} */
const nextConfig = {
  reactStrictMode: true,
  // Standalone output keeps the Docker image (deployments/docker/Dockerfile.frontend)
  // small and self-contained; `npm run dev`/`npm run build && npm start`
  // for local, non-Docker development are unaffected by this.
  output: "standalone",
  // The dashboard never talks to a veyra-server data-plane gRPC endpoint
  // directly from the browser (DEPLOYMENT_AND_SECURITY.md §10); all data
  // comes from this app's own API routes, which proxy to the backend
  // admin HTTP API configured via VEYRA_API_BASE_URL (see lib/api.js).
  env: {
    NEXT_PUBLIC_APP_NAME: "Veyra Console",
  },
};

module.exports = nextConfig;

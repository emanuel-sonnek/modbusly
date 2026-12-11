import { appendFileSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath, URL } from 'node:url'
import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import type { Plugin, ProxyOptions } from 'vite'
import { defineConfig } from 'vitest/config'

// npm run dev: the API and the launch link go to a running Modbusly
// (docs/development.md). The backend accepts only its own Host and Origin,
// so the proxy presents the backend's origin, but only for requests that
// come from the dev server's own pages; any other Origin is passed on and
// refused by the backend as before.
const backend = process.env.MODBUSLY_DEV_BACKEND ?? 'http://127.0.0.1:7502'

const proxy: ProxyOptions = {
  target: backend,
  changeOrigin: true,
  configure: (server) => {
    server.on('proxyReq', (req, incoming) => {
      const origin = incoming.headers.origin
      // "null" and other opaque origins do not parse and are passed on.
      if (origin !== undefined && URL.canParse(origin) && new URL(origin).host === incoming.headers.host) {
        req.setHeader('origin', new URL(backend).origin)
      }
    })
  },
}

// File of build.license, the licenses of every bundled package.
const licenseFile = 'third-party-licenses.md'

// build.license follows JavaScript modules only, so it misses the packages
// that reach the build through @import in src/index.css. This appends their
// licenses in the same format once the build is written.
function cssPackageLicenses(names: readonly string[]): Plugin {
  return {
    name: 'modbusly:css-package-licenses',
    apply: 'build',
    writeBundle(options) {
      if (options.dir === undefined) {
        throw new Error('css-package-licenses: the build has no output directory')
      }
      const sections = names.map((name) => {
        const dir = fileURLToPath(new URL(`./node_modules/${name}/`, import.meta.url))
        const pkg = JSON.parse(readFileSync(join(dir, 'package.json'), 'utf8')) as { version: string; license: string }
        const text = readFileSync(join(dir, 'LICENSE'), 'utf8').trim()
        return `\n## ${name} - ${pkg.version} (${pkg.license})\n\n${text}\n`
      })
      appendFileSync(join(options.dir, licenseFile), sections.join(''))
    },
  }
}

export default defineConfig({
  plugins: [react(), tailwindcss(), cssPackageLicenses(['tailwindcss', 'tw-animate-css'])],
  server: {
    proxy: { '/api': proxy, '/session': proxy },
  },
  resolve: {
    alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) },
  },
  build: {
    // The Go binary embeds this directory (internal/webui, build tag embedui).
    outDir: '../internal/webui/dist',
    emptyOutDir: true,
    // Assets inlined as data: URIs would be blocked by the Content-Security-Policy
    // in docs/security.md (only images may use data:), so always emit files.
    assetsInlineLimit: 0,
    // The licenses of every bundled package, which require their notices in
    // copies of the software: embedded and served with the web interface, and
    // part of THIRD_PARTY_NOTICES.md in the release archives
    // (scripts/third-party-notices.sh).
    license: { fileName: licenseFile },
  },
  test: {
    environment: 'jsdom',
    include: ['src/**/*.test.{ts,tsx}'],
    setupFiles: ['./src/test/setup.ts'],
  },
})

import { defineConfig } from 'vite';
import nsgoWebsite from 'nsgo-website';
import site from './site.config.ts';

const dev = process.argv.includes('dev');

export default defineConfig({
	base: process.env.BASE ?? (dev ? '/' : '/nsgo-terminal/'),
	ssr: {
		noExternal: ['@tanstack/solid-router', '@tanstack/solid-start'],
	},
	plugins: [nsgoWebsite(site, { site: process.env.SITE ?? 'https://nsgo-dev.github.io' })],
});

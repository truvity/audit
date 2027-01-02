// @ts-check
import { defineConfig } from 'astro/config';
import { familyConfig } from './family/config.mjs';
import project from './project.mjs';

export default defineConfig(familyConfig(project, new URL('./', import.meta.url)));

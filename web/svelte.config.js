import { vitePreprocess } from '@sveltejs/vite-plugin-svelte';
import { texts } from './build/texts.js';

export default {
  preprocess: [texts(), vitePreprocess()],
};

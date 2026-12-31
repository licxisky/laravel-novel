import {defineConfig} from 'vite';

export default defineConfig({
    publicDir: false,
    build: {
        outDir: 'public/build',
        emptyOutDir: true,
        rollupOptions: {
            input: ['resources/js/app.js', 'resources/sass/app.scss'],
            output: {entryFileNames: 'app.js', assetFileNames: '[name][extname]'},
        },
    },
});

import viteTsconfigPaths from 'vite-tsconfig-paths';
import { defineConfig } from 'vitest/config';

export default defineConfig({
  plugins: [viteTsconfigPaths()],
  test: {
    environment: 'node',
    include: ['src/**/*.{test,spec}.{ts,tsx}'],
    reporters: 'default',
    // @uiw/react-md-editor 4.2 marks its ESM build as "type": "module" and
    // that entry imports CSS. Node cannot load the CSS file when Vitest
    // externalizes the package, so the package has to be transformed.
    server: {
      deps: {
        inline: ['@uiw/react-md-editor']
      }
    }
  }
});

import { build } from 'esbuild';

const tests = process.argv.includes('--tests');
const common = { bundle: true, platform: 'node', target: 'node20', format: 'cjs', sourcemap: true, logLevel: 'info' };

if (tests) {
  await build({ ...common, entryPoints: { 'test/runTest': 'test/integration/runTest.ts', 'test/suite': 'test/integration/suite.ts' }, outdir: 'out', external: ['vscode'] });
} else {
  await build({ ...common, entryPoints: { extension: 'src/extension.ts' }, outdir: 'out', external: ['vscode'], minify: true });
}

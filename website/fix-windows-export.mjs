import { copyFile, readdir } from 'node:fs/promises';
import { join, sep } from 'node:path';

// Next 16.5 on Windows emits nested segment paths, while the static
// router requests a dot-separated filename beside the route's HTML.
if (process.platform === 'win32') {
  const output = 'out';
  for (const name of await readdir(output, { recursive: true })) {
    const parts = name.split(sep);
    const segment = parts.findIndex(part => part.startsWith('__next.'));
    if (segment < 0 || segment === parts.length - 1 || !name.endsWith('.txt')) continue;
    const filename = parts.slice(segment).join('.');
    await copyFile(join(output, name), join(output, ...parts.slice(0, segment), filename));
  }
}

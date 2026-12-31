import path from 'node:path';
import { desktopDir } from '../files.js';
import { writeLauncherScript } from '../launcher-script.js';

export const wrapperPath = home => path.join(desktopDir(home), 'bin', 'afm-stage-chrome');

// AFM launches this via AFM_CHROME_EXECUTABLE; it uses the app's runtime (no Node) and holds no secret.
export const writeWrapper = (home, launcher, broker) => writeLauncherScript(wrapperPath(home), launcher, ['--desktop-broker=' + broker]);

// AFM never installs it: this runs the shipped copy, so a clean Mac needs no Node or npm.
export const mcpWrapperPath = home => path.join(desktopDir(home), 'bin', 'chrome-devtools-mcp');
export const writeMcpWrapper = (home, mcp) => writeLauncherScript(mcpWrapperPath(home), mcp);

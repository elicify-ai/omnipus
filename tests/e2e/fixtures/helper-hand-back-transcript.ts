import fs from 'node:fs';
import path from 'node:path';
import type { GatewayProcess } from './gateway-process';

// Identities and partition key in the synthetic saved transcript.
const SOURCE_AGENT = '6c7c915a-e8a8-4e76-a02b-28dadc6a6c7c';
const SOURCE_SESSION = `main-session-01MATBHPS9CHEM8F46Q4WF48CW+${SOURCE_AGENT}`;
const SOURCE_DAY = '2026-12-27';

export function seedHelperHandBackTranscript(gateway: GatewayProcess, sessionId: string, agentId: string) {
  gateway.assertStoppedForFixture();
  const dir = path.join(gateway.homeDir, 'sessions', sessionId);
  const transcript = path.join(dir, 'transcript.jsonl');
  const dayMark = path.join(dir, 'transcript.day');
  if ((fs.statSync(transcript, { throwIfNoEntry: false })?.size ?? 0) !== 0) {
    throw new Error('SETUP: the isolated session must have an empty transcript before seeding');
  }
  const existingDay = fs.existsSync(dayMark) ? fs.readFileSync(dayMark, 'utf8').trim() : '';
  const day = existingDay || new Date().toISOString().slice(0, 10);
  const source = fs.readFileSync(new URL('./helper-hand-back-transcript.jsonl', import.meta.url), 'utf8');
  const lines = source.trimEnd().split('\n');
  if (lines.length !== 88) throw new Error(`SETUP: expected 88 saved records, found ${lines.length}`);

  // Each address points to an earlier UTF-8 byte position, not a row number.
  // Rebase it after replacing the parent session/agent IDs and the active day.
  const positions = new Map<number, number>();
  let originalOffset = 0;
  let seededOffset = 0;
  const seeded = lines.map((line) => {
    const record = line
      .replaceAll(SOURCE_SESSION, () => sessionId)
      .replaceAll(SOURCE_AGENT, () => agentId)
      .replaceAll(`"partition_key":"${SOURCE_DAY}"`, `"partition_key":"${day}"`)
      .replace(/("byte_offset":)(\d+)/g, (_, field: string, oldOffset: string) => {
        const offset = positions.get(Number(oldOffset));
        if (offset === undefined) throw new Error(`SETUP: no earlier saved record at byte ${oldOffset}`);
        return `${field}${offset}`;
      });
    positions.set(originalOffset, seededOffset);
    originalOffset += Buffer.byteLength(line) + 1;
    seededOffset += Buffer.byteLength(record) + 1;
    return record;
  });
  if (!existingDay) fs.writeFileSync(dayMark, `${day}\n`, { mode: 0o600 });
  fs.writeFileSync(transcript, seeded.join('\n') + '\n', { mode: 0o600 });
}

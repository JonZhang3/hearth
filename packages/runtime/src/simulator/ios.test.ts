import { afterEach, expect, spyOn, test } from 'bun:test';
import { SimulatorDeviceSchema } from '@hearth/contracts';
import { IOSSimulatorDriver } from './ios';
const device = SimulatorDeviceSchema.parse({
  id: 'ios:test',
  nativeId: '00000000-0000-4000-8000-000000000001',
  platform: 'ios',
  name: 'Test',
  osVersion: '18',
  state: 'running',
  capabilities: [],
});
const listing = (state: string) =>
  Buffer.from(
    JSON.stringify({
      devices: { ios: [{ udid: device.nativeId, name: 'Test', state, isAvailable: true }] },
    }),
  );
const mocks: Array<{ mockRestore(): void }> = [];
afterEach(() => {
  for (const mock of mocks) mock.mockRestore();
  mocks.length = 0;
});
function setup(run: (args: string[]) => Promise<Buffer>) {
  const driver = new IOSSimulatorDriver();
  const mock = spyOn(
    driver as unknown as { run(args: string[]): Promise<Buffer> },
    'run',
  ).mockImplementation(run);
  mocks.push(mock);
  return { driver, mock };
}
test('already stopped iOS device does not receive a second shutdown command', async () => {
  const { driver, mock } = setup(async () => listing('Shutdown'));
  await driver.shutdown(device);
  expect(mock.mock.calls.map((call) => call[0][0])).toEqual(['list']);
});
test('a concurrent shutdown is accepted only after rechecking actual device state', async () => {
  let queries = 0;
  const { driver } = setup(async (args) => {
    if (args[0] === 'list') return listing(++queries === 1 ? 'Booted' : 'Shutdown');
    throw new Error('405');
  });
  await expect(driver.shutdown(device)).resolves.toBeUndefined();
  expect(queries).toBe(2);
});
test('real shutdown failures remain failures when device is still running', async () => {
  const { driver } = setup(async (args) => {
    if (args[0] === 'list') return listing('Booted');
    throw new Error('permission denied');
  });
  await expect(driver.shutdown(device)).rejects.toThrow('permission denied');
});

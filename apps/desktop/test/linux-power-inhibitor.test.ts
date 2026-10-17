import { test, expect } from 'bun:test';
import { EventEmitter } from 'node:events';
import { PassThrough } from 'node:stream';
import { LinuxPowerInhibitor } from '../src/main/linux-power-inhibitor';
import { PowerService } from '../src/main/power-service';

function fixture() {
  const children: Array<
    EventEmitter & { stdin: PassThrough; stdout: PassThrough; stderr: PassThrough }
  > = [];
  const commands: unknown[][] = [];
  let changes = 0;
  const inhibitor = new LinuxPowerInhibitor(() => changes++, ((...args: unknown[]) => {
    commands.push(args);
    const child = Object.assign(new EventEmitter(), {
      stdin: new PassThrough(),
      stdout: new PassThrough(),
      stderr: new PassThrough(),
    });
    children.push(child);
    return child;
  }) as never);
  return { inhibitor, children, commands, changes: () => changes };
}

test('Linux uses noninteractive sleep and lid locks and waits for a holder acknowledgement', () => {
  const { inhibitor, children, commands } = fixture();
  inhibitor.start();
  inhibitor.start();
  expect(commands.length).toBe(1);
  expect(commands[0]![1]).toContain('--no-ask-password');
  expect(commands[0]![1]).toContain('--what=sleep:handle-lid-switch');
  expect(commands[0]![1]).toContain('/bin/cat');
  expect(inhibitor.status.state).toBe('requesting');
  children[0]!.stdout.write('hearth-power-');
  expect(inhibitor.status.state).toBe('requesting');
  children[0]!.stdout.write('ready\n');
  expect(inhibitor.status.state).toBe('requested');
  inhibitor.stop();
  expect(children[0]!.stdin.destroyed).toBe(true);
});

test('intentional stop handles late pipe and process errors without reactivation', () => {
  const { inhibitor, children, changes } = fixture();
  inhibitor.start();
  const child = children[0]!;
  inhibitor.stop();
  child.stdin.emit('error', new Error('late pipe error'));
  child.emit('error', new Error('late spawn error'));
  child.emit('exit', 1);
  expect(changes()).toBe(0);
  expect(inhibitor.status.state).toBe('off');
  child.emit('close');
});

test('missing commands and permission denial suppress automatic retries', () => {
  for (const missing of [true, false]) {
    const { inhibitor, children, commands } = fixture();
    inhibitor.start();
    if (missing)
      children[0]!.emit('error', Object.assign(new Error('missing'), { code: 'ENOENT' }));
    else {
      children[0]!.stderr.write('Interactive authentication required.');
      children[0]!.emit('exit', 1);
    }
    expect(inhibitor.status.error).toBe(missing ? 'unavailable' : 'permission');
    inhibitor.start();
    expect(commands.length).toBe(1);
    inhibitor.resetFailure();
    inhibitor.start();
    expect(commands.length).toBe(2);
    inhibitor.stop();
  }
});

test('transient errors release the pipe and throttle repeated activity events', () => {
  const { inhibitor, children, commands, changes } = fixture();
  inhibitor.start();
  children[0]!.emit('error', new Error('service failed'));
  children[0]!.emit('exit', 1);
  expect(changes()).toBe(1);
  expect(children[0]!.stdin.destroyed).toBe(true);
  expect(inhibitor.status.error).toBe('service');
  inhibitor.start();
  expect(commands.length).toBe(1);
  inhibitor.stop();
});

test('permanent lid failures remain visible across tasks until preferences are reset', () => {
  for (const missing of [true, false]) {
    const { inhibitor, children, commands } = fixture();
    let active = false;
    const service = new PowerService(
      { preventSleep: true, keepAwakeOnLidClose: true },
      {
        start: () => {
          active = true;
          return 1;
        },
        stop: () => {
          active = false;
        },
        isStarted: () => active,
      },
      () => {},
      'linux',
      () => inhibitor,
    );
    try {
      service.setWorkingCount(1);
      if (missing)
        children[0]!.emit('error', Object.assign(new Error('missing'), { code: 'ENOENT' }));
      else {
        children[0]!.stderr.write('Interactive authentication required.');
        children[0]!.emit('exit', 1);
      }
      const failure = { state: 'failed', error: missing ? 'unavailable' : 'permission' };
      expect(service.getStatus().lid).toEqual(failure);
      service.setWorkingCount(0);
      service.setWorkingCount(1);
      expect(service.getStatus().lid).toEqual(failure);
      expect(commands.length).toBe(1);
      service.update({ keepAwakeOnLidClose: false });
      expect(service.getStatus().lid).toEqual({ state: 'off', error: null });
      service.update({ keepAwakeOnLidClose: true });
      expect(commands.length).toBe(2);
      children[1]!.stdout.write('hearth-power-ready\n');
      expect(service.getStatus().lid).toEqual({ state: 'requested', error: null });
    } finally {
      service.dispose();
    }
  }
});

import type { SimulatorAction, SimulatorDevice, SimulatorEnvironment } from '@hearth/contracts';
import type { SimulatorVideoFrame } from './native-client.ts';

export interface SimulatorDriver {
  discover(): Promise<{ environment: SimulatorEnvironment; devices: SimulatorDevice[] }>;
  boot(device: SimulatorDevice): Promise<void>;
  shutdown(device: SimulatorDevice): Promise<void>;
  screenshot(device: SimulatorDevice): Promise<Buffer>;
  input(
    device: SimulatorDevice,
    action: SimulatorAction,
  ): Promise<{ accepted?: number; dropped?: number }>;
  stream?(
    device: SimulatorDevice,
    frame: (frame: SimulatorVideoFrame) => void,
    failed: (error: Error) => void,
  ): Promise<() => Promise<void>>;
  close(): Promise<void>;
}

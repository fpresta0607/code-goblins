import type { Disk, Gpu, Memory, Processors, ResourceWatch } from "./types";
import { DiskMeter } from "./DiskMeter";
import { useLiveMeters } from "./live-meters";
import { MemoryMeter } from "./MemoryMeter";
import { ResourceMeter } from "./resource-meter";

// The machine's meters over the queue: memory with the pools, disk, CPU, GPU
// and the watch's rows, or disk alone while memory cannot be read. They show
// the readings the supervisor's beat sends every second apart from the
// snapshot (#3395), and the snapshot's until the first beat, so a reading
// redraws this box alone.
export function MachineMeters({ memory, disk, processors, gpu, resources }: { memory: Memory | null; disk: Disk | null; processors: Processors | null; gpu: Gpu | null; resources: ResourceWatch | null }) {
  const live = useLiveMeters();
  const shownMemory = live?.memory ?? memory, shownDisk = live?.disk ?? disk;
  if (shownMemory) return <MemoryMeter memory={shownMemory} disk={shownDisk} processors={live?.processors ?? processors} gpu={live?.gpu ?? gpu} resources={resources} />;
  return shownDisk && <div className="memory"><DiskMeter disk={shownDisk} />{resources && <ResourceMeter watch={resources} />}</div>;
}

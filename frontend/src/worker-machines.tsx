import { useEffect, useState } from "react";
import { message, reportToCeo, request } from "./api";
import { array, number, object, string, type Run } from "./types";
import { freeGigabytes } from "./start";
import { MachineRun } from "./machine-run";

// How often the list reads the machines again while the board shows: a
// machine beats every ten seconds.
const READ_EVERY_MS = 5000;

interface WorkerMachine {
  name: string;
  isConnected: boolean;
  goblins: number;
  freeMemory: number;
  // address is the one it was added by, "" for one paired by a link.
  address: string;
}

function parseMachines(value: unknown): WorkerMachine[] {
  return array(object(value).machines).map((each) => {
    const machine = object(each);
    return { name: string(machine.name), isConnected: string(machine.state) === "connected", goblins: number(machine.goblins), freeMemory: number(machine.free_memory), address: string(machine.address) };
  });
}

// The owner's other machines that work for this board (goblins link), each
// connected, with its goblins and free memory, or out of reach. With none
// paired it shows nothing. On this PC, whose SSH reaches them, the row of a
// machine added by its address offers Restart and Leave.
export function WorkerMachines({ instance, runs, connected }: { instance: string; runs: Run[]; connected: boolean }) {
  const [machines, setMachines] = useState<WorkerMachine[]>([]);
  useEffect(() => {
    const read = () => {
      if (document.hidden) return;
      void request("/api/link/machines").then((value) => setMachines(parseMachines(value))).catch((error: unknown) => reportToCeo("the machines that work for this board", message(error)));
    };
    read();
    const every = setInterval(read, READ_EVERY_MS);
    document.addEventListener("visibilitychange", read);
    return () => { clearInterval(every); document.removeEventListener("visibilitychange", read); };
  }, []);
  if (!machines.length) return null;
  const isThisPC = location.hostname === "127.0.0.1" || location.hostname === "[::1]";
  return <section className="worker-machines" aria-label="Machines that work for this board">
    <ul>{machines.map((machine) => <li key={machine.name}>
      <span className="worker-machine-name">{machine.name}</span>
      <span className={"worker-machine-state" + (machine.isConnected ? " connected" : "")}>{machine.isConnected ? "Connected" : "Out of reach"}</span>
      {machine.isConnected && <span className="worker-machine-reading">{machine.goblins === 1 ? "1 goblin" : `${machine.goblins} goblins`}{machine.freeMemory > 0 && `, ${freeGigabytes(machine.freeMemory)} GB free`}</span>}
      {isThisPC && machine.address && <div className="worker-machine-actions">
        <MachineRun action="restart" machine={machine.name} instance={instance} runs={runs} connected={connected} />
        <MachineRun action="leave" machine={machine.name} instance={instance} runs={runs} connected={connected} />
      </div>}
    </li>)}</ul>
  </section>;
}

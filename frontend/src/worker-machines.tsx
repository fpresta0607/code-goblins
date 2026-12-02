import { useEffect, useState } from "react";
import { message, reportToCeo, request } from "./api";
import { array, number, object, string } from "./types";
import { freeGigabytes } from "./start";

// How often the list reads the machines again while the board shows: a
// machine beats every ten seconds.
const READ_EVERY_MS = 5000;

interface WorkerMachine {
  name: string;
  isConnected: boolean;
  goblins: number;
  freeMemory: number;
}

function parseMachines(value: unknown): WorkerMachine[] {
  return array(object(value).machines).map((each) => {
    const machine = object(each);
    return { name: string(machine.name), isConnected: string(machine.state) === "connected", goblins: number(machine.goblins), freeMemory: number(machine.free_memory) };
  });
}

// The owner's other machines that work for this board (goblins link), each
// connected, with its goblins and free memory, or out of reach. With none
// paired it shows nothing.
export function WorkerMachines() {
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
  return <section className="worker-machines" aria-label="Machines that work for this board">
    <ul>{machines.map((machine) => <li key={machine.name}>
      <span className="worker-machine-name">{machine.name}</span>
      <span className={"worker-machine-state" + (machine.isConnected ? " connected" : "")}>{machine.isConnected ? "Connected" : "Out of reach"}</span>
      {machine.isConnected && <span className="worker-machine-reading">{machine.goblins === 1 ? "1 goblin" : `${machine.goblins} goblins`}{machine.freeMemory > 0 && `, ${freeGigabytes(machine.freeMemory)} GB free`}</span>}
    </li>)}</ul>
  </section>;
}

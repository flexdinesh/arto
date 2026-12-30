import type { ReactNode } from "react"
import { Format } from "./icons"

// Stand-ins for artifacts without a picture: the shape each format has when it
// is open, in its own hue, on a 152 by 80 canvas cut off at the bottom. They
// show the kind, never the content. Lengths come from the artifact's id, so
// neighbours of one kind differ and a row always looks the same.

type Random = () => number
function randomFrom(id: string): Random {
  let state = 7
  for (const char of id) state = (state * 31 + char.charCodeAt(0)) >>> 0
  return () => (state = (Math.imul(state, 1103515245) + 12345) >>> 0) / 2 ** 32
}

const times = (count: number, draw: (index: number) => ReactNode) =>
  Array.from({ length: count }, (_, index) => <g key={index}>{draw(index)}</g>)

type Tone = "line" | "strong"
const tones: Record<Tone, string> = { line: "sketch__line", strong: "sketch__strong" }

function Bar({ x, y, w, h = 2.5, tone = "line" }: { x: number; y: number; w: number; h?: number; tone?: Tone }) {
  return <rect className={tones[tone]} x={x} y={y} width={w} height={h} rx={h / 2} />
}
function Block({ x, y, w, h }: { x: number; y: number; w: number; h: number }) {
  return <rect className="sketch__soft" x={x} y={y} width={w} height={h} rx={2} />
}
function Sheet({ x, y, w, h = 92, r = 2 }: { x: number; y: number; w: number; h?: number; r?: number }) {
  return <rect className="sketch__sheet" x={x + 0.5} y={y + 0.5} width={w - 1} height={h - 1} rx={r} />
}
const Rule = ({ d }: { d: string }) => <path className="sketch__rule" d={d} />
const page = <Sheet x={36} y={11} w={80} />

const drawings: Record<string, (random: Random, count: number) => ReactNode> = {
  page(random) {
    const figure = 1 + Math.floor(random() * 3)
    return (
      <>
        {page}
        <Bar x={44} y={20} w={34 + random() * 24} h={4} tone="strong" />
        {times(3, (i) => {
          const y = 31 + i * 21
          return i + 1 === figure ? (
            <Block x={44} y={y} w={64} h={15} />
          ) : (
            <>
              <Bar x={44} y={y} w={54 + random() * 10} />
              <Bar x={44} y={y + 6} w={54 + random() * 10} />
              <Bar x={44} y={y + 12} w={24 + random() * 24} />
            </>
          )
        })}
      </>
    )
  },
  markdown(random) {
    return (
      <>
        {page}
        <path className="sketch__sign" d="M46.5 18.5v7M50.5 18.5v7M44.5 20.5h8M44.5 23.5h8" />
        <Bar x={57} y={20} w={24 + random() * 20} h={4} tone="strong" />
        {times(2, (i) => (
          <>
            <Bar x={44} y={32 + i * 31} w={48 + random() * 16} />
            <Bar x={44} y={38 + i * 31} w={28 + random() * 24} />
            {times(2, (n) => (
              <>
                <circle className="sketch__strong" cx={46} cy={47.25 + i * 31 + n * 6.5} r={1.4} />
                <Bar x={51} y={46 + i * 31 + n * 6.5} w={22 + random() * 32} />
              </>
            ))}
          </>
        ))}
      </>
    )
  },
  txt: (random) => (
    <>
      {page}
      {times(10, (i) => i % 4 !== 3 && <Bar x={44} y={20 + i * 6} w={18 + random() * 46} />)}
    </>
  ),
  log(random) {
    const hot = 2 + Math.floor(random() * 4)
    return times(9, (i) => {
      const y = 10 + i * 8.5
      const tone = i === hot ? "strong" : "line"
      return (
        <>
          {i === hot && <Block x={-2} y={y - 3} w={156} h={8.5} />}
          <Bar x={12} y={y} w={17} />
          <Bar x={34} y={y} w={9} tone={tone} />
          <Bar x={48} y={y} w={30 + random() * 62} tone={tone} />
        </>
      )
    })
  },
  json(random) {
    const depths = [1, 1, 2, 2, 1, 1, 2, 1]
    return (
      <>
        <Rule d="M16 18v62M27 36v14" />
        <Bar x={14} y={11} w={3} tone="strong" />
        {times(depths.length, (i) => {
          const x = 14 + (depths[i] ?? 1) * 11
          const name = 12 + random() * 14
          return (
            <>
              <Bar x={x} y={19.5 + i * 8.5} w={name} tone="strong" />
              <Bar x={x + name + 5} y={19.5 + i * 8.5} w={12 + random() * 36} />
            </>
          )
        })}
      </>
    )
  },
  csv: (random) => (
    <>
      <Block x={12} y={11} w={150} h={12} />
      <Rule d="M12 11v69M50 11v69M80 11v69M110 11v69M12 11h140M12 23h140M12 35h140M12 47h140M12 59h140M12 71h140" />
      {times(6, (row) =>
        [50, 80, 110, 152].map((end, column) => {
          const w = column ? 8 + random() * 12 : 14 + random() * 14
          return (
            <Bar
              key={end}
              x={column ? end - w - 6 : 17}
              y={15.75 + row * 12}
              w={w}
              tone={row ? "line" : "strong"}
            />
          )
        }),
      )}
    </>
  ),
  html: (random) => (
    <>
      <Sheet x={16} y={11} w={120} r={3} />
      <Rule d="M17 21.5h118" />
      {[22, 27, 32].map((x) => (
        <circle key={x} className="sketch__line" cx={x} cy={16.5} r={1.5} />
      ))}
      <Bar x={25} y={30} w={36 + random() * 20} h={4} tone="strong" />
      <Bar x={25} y={39} w={44} />
      <Bar x={25} y={47} w={20} h={7} tone="strong" />
      <Block x={92} y={28} w={34} h={28} />
      {[25, 60, 95].map((x) => (
        <Block key={x} x={x} y={63} w={31} h={26} />
      ))}
    </>
  ),
  design: (random) => (
    <>
      <Sheet x={18} y={13} w={93} r={3} />
      <Rule d="M19 23.5h91" />
      <Bar x={26} y={31} w={26 + random() * 14} h={4} tone="strong" />
      <Bar x={26} y={40} w={40} />
      <Bar x={26} y={46} w={32} />
      <Block x={26} y={55} w={56} h={30} />
      <Sheet x={94} y={22} w={38} r={5} />
      <Bar x={108} y={26.5} w={10} h={2} />
      <Block x={100} y={34} w={26} h={17} />
      <Bar x={100} y={56} w={14 + random() * 10} h={3} tone="strong" />
      <Bar x={100} y={63} w={24} />
      <Bar x={100} y={70} w={26} h={7} tone="strong" />
    </>
  ),
  slides(random, count) {
    const behind = Math.max(0, Math.min(count, 3) - 1)
    return (
      <>
        {times(behind, (i) => {
          const back = behind - i
          return <Sheet x={29 + back * 4} y={15 - back * 4} w={94 - back * 8} h={54} />
        })}
        <Sheet x={29} y={15} w={94} h={54} />
        <Bar x={39} y={25} w={34 + random() * 18} h={4.5} tone="strong" />
        <Bar x={39} y={36} w={34} />
        <Bar x={39} y={42} w={28} />
        <Bar x={39} y={48} w={31} />
        {times(4, (i) => {
          const h = 8 + random() * 18
          return (
            <rect
              className={tones[i === 3 ? "strong" : "line"]}
              x={84 + i * 8}
              y={60 - h}
              width={5}
              height={h}
              rx={1}
            />
          )
        })}
      </>
    )
  },
  mermaid: () => (
    <>
      <Rule d="M76 27v12M40 53v-8q0-6 6-6h60q6 0 6 6v8" />
      {[
        [58, 12],
        [22, 53],
        [94, 53],
      ].map(([x = 0, y = 0]) => (
        <g key={x}>
          <Sheet x={x} y={y} w={36} h={15} />
          <Bar x={x + 8} y={y + 6.25} w={20} />
        </g>
      ))}
    </>
  ),
  image: () => (
    <>
      <path className="sketch__soft" d="M0 66 44 30l30 26 18-14 60 34v8H0z" />
      <circle className="sketch__line" cx={112} cy={22} r={8} />
    </>
  ),
}

// count is the number of slides; other formats ignore it.
export function Sketch({ format, id, count = 1 }: { format: string; id: string; count?: number }) {
  const draw = drawings[format] ?? drawings.page
  return (
    <svg className="sketch" viewBox="0 0 152 80" preserveAspectRatio="xMidYMin slice" aria-hidden="true">
      {draw?.(randomFrom(id), count)}
    </svg>
  )
}

// A group's stand-in: the formats of its first artifacts, numbered in a series.
export function Stack({ formats, numbered }: { formats: string[]; numbered: boolean }) {
  return (
    <div className="lib-stack">
      {formats.slice(0, 3).map((format, index) => (
        <span className="lib-stack__sheet" key={index}>
          {numbered && <span className="lib-stack__part">{index + 1}</span>}
          <Format format={format} />
        </span>
      ))}
    </div>
  )
}

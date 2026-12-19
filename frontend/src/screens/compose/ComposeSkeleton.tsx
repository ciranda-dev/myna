// SPDX-License-Identifier: AGPL-3.0-only

import { useNav } from "@/lib/route";
import { Button } from "@/ui/Button";
import { LockLine, Skeleton, SkeletonRows, skelWidth } from "@/ui/Bits";
import { useT } from "@/i18n/index";

export function ChipsSkeleton() {
  const t = useT();
  return (
    <SkeletonRows
      count={1}
      label={t("compose.loadingAccounts")}
      row={() => (
        <div className="groups">
          {[2, 1, 1].map((n, g) => (
            <div className="grp" key={g}>
              <Skeleton w={22} h={22} r={6} />
              {Array.from({ length: n }, (_, i) => (
                <Skeleton key={i} w={[148, 126, 162][(g + i) % 3]} h={40} r={999} />
              ))}
              <Skeleton w={132} h={40} r={999} />
            </div>
          ))}
        </div>
      )}
    />
  );
}

function Lines({ n }: { n: number }) {
  return (
    <>
      {Array.from({ length: n }, (_, i) => (
        <div className="field" key={i}>
          <Skeleton w={skelWidth(i, 0.4)} h={14} />
          <Skeleton w="100%" h={i === 1 ? 88 : 48} r={14} />
        </div>
      ))}
    </>
  );
}

export function ComposeSkeleton({ batch, empty, rows = 3 }: { batch?: boolean; empty?: boolean; rows?: number }) {
  const t = useT();
  const { go } = useNav();
  const head = (
    <div className="head drag">
      <Button variant="ghost" icon="back" className="nodrag" onClick={() => go({ to: "posts", view: "all" })}>
        {t("compose.posts")}
      </Button>
      <h1>{t(batch ? "compose.newBatch" : "compose.newPost")}</h1>
      <span className="grow" />
      {empty ? <Skeleton w={250} h={14} /> : null}
    </div>
  );
  if (empty) {
    return (
      <>
        {head}
        <div className="cmp-empty doodle" role="status" aria-busy="true" aria-label={t("compose.loadingAccounts")}>
          <div className="dropzone">
            <span className="dz">
              <Skeleton w={84} h={84} circle />
              <Skeleton w={280} h={28} />
              <Skeleton w={400} h={14} />
              <Skeleton w={340} h={14} />
              <Skeleton w={170} h={48} r={14} />
            </span>
          </div>
        </div>
        <LockLine />
      </>
    );
  }
  return (
    <>
      {head}
      <div className={"cmp doodle" + (batch ? " bcmp" : "")} role="status" aria-busy="true" aria-label={t(batch ? "compose.readingFiles" : "compose.loading")}>
        <section className="said">
          <div className="sec">
            <h2>{t(batch ? "compose.sayEachOnce" : "compose.sayItOnce")}</h2>
          </div>
          {batch ? (
            <div className="ball">
              <Skeleton w={150} h={12} />
              <Lines n={1} />
              <div className="two">
                <Lines n={1} />
                <Lines n={1} />
              </div>
              <Skeleton w="80%" h={13} />
            </div>
          ) : null}
          {batch ? (
            <ol className="blist">
              {Array.from({ length: Math.min(rows, 8) }, (_, i) => (
                <li className="bitem" key={i}>
                  <div className="brow">
                    <Skeleton w={16} h={18} r={4} />
                    <Skeleton w={14} h={13} />
                    <Skeleton w={30} h={44} r={8} />
                    <span className="bt">
                      <Skeleton w="100%" h={34} r={10} />
                      <Skeleton w={skelWidth(i)} h={12} />
                    </span>
                    <span className="bd">
                      <Skeleton w="100%" h={34} r={10} />
                    </span>
                    <Skeleton w={118} h={28} r={8} />
                  </div>
                </li>
              ))}
            </ol>
          ) : (
            <>
              <div className="media">
                <Skeleton w={90} h={160} r={10} />
                <div className="col tight10">
                  <Skeleton w="70%" h={15} />
                  <Skeleton w="45%" h={12} />
                  <Skeleton w={84} h={12} />
                </div>
              </div>
              <Lines n={3} />
            </>
          )}
        </section>
        <section className="echoes">
          <div className="sec">
            <h2>{t("compose.postTo")}</h2>
          </div>
          <ChipsSkeleton />
          <Lines n={2} />
        </section>
      </div>
      <div className="foot">
        <span className="sum">
          <Skeleton w={220} h={14} />
        </span>
        <Skeleton w={190} h={56} r={16} />
      </div>
    </>
  );
}

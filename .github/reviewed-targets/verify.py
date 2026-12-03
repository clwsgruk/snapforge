"""Read-only online guards. Run in the controller checkout with the fetched data objects."""
import json, os, re, subprocess, sys, urllib.request
from pathlib import Path
api="repos/clwsgruk/snapforge"
run=47150097848
plan="a49aa3a12fd8f2c39cbacc0a06b2eea32f2dd42d"
recovery="88d575593d79c36618399972d2940ee5173364ce"
baseline="68166f47c9ed9d14b396be0149ea877b6ea74e7a"
def require(ok,message):
    if not ok: raise SystemExit(message)
def gh(path):
    return json.loads(subprocess.check_output(["gh","api",path]))
def raw(path):
    return subprocess.check_output(["gh","api","--allow-escape-sequences",path]).decode()
def obj(sha,path):
    return json.loads(subprocess.check_output(["git","show",sha+":"+path]))
def trusted(commit):
    c=gh(api+"/commits/"+commit)
    require(c["sha"]==commit and c["commit"]["verification"]["verified"] and c["author"]["id"]==363120791 and c["committer"]["id"]==19864447,"untrusted publisher commit")
def source(run_id):
    r=gh(api+"/actions/runs/"+str(run_id))
    require(r["id"]==run_id and r["path"]==".github/workflows/monitor.yaml" and r["run_attempt"]==1
            and r["head_branch"]=="gha" and r["head_repository"]["full_name"]=="clwsgruk/snapforge","unexpected monitor source")
    return r
def public(route):
    req=urllib.request.Request("https://api.github.com/"+route,headers={"User-Agent":"snapforge-cutover-readonly","Accept":"application/vnd.github+json"})
    with urllib.request.urlopen(req,timeout=20) as response:
        return json.load(response)
def current():
    run_id=int(os.environ["GITHUB_RUN_ID"]); sha=os.environ["GITHUB_SHA"]; head=os.environ["ADMISSION_HEAD"]
    require(os.environ["GITHUB_RUN_ATTEMPT"]=="1" and re.fullmatch("[0-9a-f]{40}",head),"invalid fresh run coordinates")
    r=source(run_id)
    require(r["event"]=="workflow_dispatch" and r["status"]=="in_progress" and r["head_sha"]==sha,"unexpected active monitor")
    require(gh(api+"/git/ref/heads/data")["object"]["sha"]==head,"publisher head advanced")
    trusted(head)
def verify_original():
    mode=os.environ.get("ADMIT_REVIEWED_FYI")
    require(mode in ("true","false"),"commissioning must set ADMIT_REVIEWED_FYI to true or false")
    origin=source(run)
    require(origin["head_sha"]=="beb9b9479231836e1b276503123b20454372f16d" and origin["status"]=="completed" and origin["conclusion"]=="failure","original run changed")
    for sha in [baseline,recovery,plan]: trusted(sha)
    jobs=gh(api+f"/actions/runs/{run}/attempts/1/jobs?per_page=100")
    require(jobs["total_count"]==len(jobs["jobs"])==66,"incomplete original job enumeration")
    original=obj(plan,f"runs/{run}/plan.json")["effects"]["include"]
    d=obj(plan,"dashboard.json")
    for item in original:
        op=obj(recovery,f"operations/{item['id']}/state.json")
        recorded=op["terminal_recovery"]; job=next(j for j in jobs["jobs"] if j["id"]==recorded["job_id"])
        require(job["name"].endswith(f" / Effect [{item['id']}]") and job["conclusion"]=="failure" and
                any(s["name"]=="Execute or reconcile the reserved effect" and s["conclusion"]=="failure" for s in job["steps"]) and
                any(s["name"]=="Upload the effect result" and s["conclusion"]=="skipped" for s in job["steps"]),"unexpected original worker results")
        a=next(a for a in d["pending_actions"] if a["id"]==op["operation"]["subject"]["action_id"])
        fx=a["effect"]; target="repos/"+item["repository"]
        if item["route"]=="enable-workflow":
            route=target+"/actions/workflows/"+str(fx["workflow_id"])
            e="read workflow before confirming enable: HTTP 403"
            live=public(route)
            require(live["id"]==fx["workflow_id"] and live["state"]=="disabled_inactivity" and live["html_url"]==fx["workflow_url"],"workflow no longer inactive")
        elif item["route"]=="rerun":
            route=target+"/actions/runs/"+str(fx["run"]["run_id"])
            e="apply guarded rerun: revalidate workflow run: HTTP 403"
            live=public(route)
            require(live["run_attempt"]==1 and live["status"]=="completed" and live["conclusion"]=="failure" and live["head_sha"]==fx["head_sha"],"bound failed attempt changed")
        else:
            require(item["route"]=="notify" and item["id"]=="op-auto-apply-260dda77c8b1b4f17dbe8162db54906a" and item["repository"]=="snapcrafters/luanti" and fx["issue_number"]==67 and fx["issue_kind"]=="issue","unexpected FYI action")
            if mode=="true":
                verifier=os.environ.get("ADMISSION_VALIDATOR",str(Path(__file__).resolve().parent/"admit"))
                subprocess.run([verifier,"--verify-fyi"],check=True)
            route=target+"/issues/"+str(fx["issue_number"])
            e="apply guarded FYI: read notification candidate: HTTP 403"
        logs=raw(api+f"/actions/jobs/{job['id']}/logs")
        denied=[line for line in logs.splitlines() if e in line]
        require(len(denied)==1 and "`snapcrafters` forbids access via a personal access token (classic)" in denied[0] and
                "(https://api.github.com/"+route+")" in denied[0],"missing reviewed GET rejection")
if __name__=="__main__":
    if sys.argv[1:]==["--original"]: verify_original()
    else: current();verify_original();current()

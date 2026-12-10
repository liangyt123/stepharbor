import argparse
import json
import os
import time
from typing import Annotated, TypedDict

import psycopg
from langgraph.checkpoint.postgres import PostgresSaver
from langgraph.graph import END, START, StateGraph
from psycopg import sql
from psycopg.conninfo import make_conninfo
from psycopg.rows import dict_row
from psycopg_pool import ConnectionPool


def merge_values(left: dict[str, int], right: dict[str, int]) -> dict[str, int]:
    return left | right


class State(TypedDict):
    values: Annotated[dict[str, int], merge_values]


def node_function(node_id, weight, parents):
    def compute(state):
        return {"values": {node_id: weight + sum(state["values"][p] for p in parents)}}
    return compute


def workload(shape, size):
    builder = StateGraph(State)
    expected = {}
    for i in range(size):
        node_id, weight = f"n{i}", 1
        if i == 0:
            parents = []
        elif shape == "chain":
            parents = [f"n{i - 1}"]
        elif i < size - 1:
            parents, weight = ["n0"], i
        else:
            parents = [f"n{k}" for k in range(1, size - 1)]
        expected[node_id] = weight + sum(expected[p] for p in parents)
        builder.add_node(node_id, node_function(node_id, weight, parents))
        if not parents:
            builder.add_edge(START, node_id)
        elif len(parents) == 1:
            builder.add_edge(parents[0], node_id)
        else:
            builder.add_edge(parents, node_id)
    builder.add_edge(f"n{size - 1}", END)
    return builder, expected


def run(shape, nodes, trials):
    dsn = os.environ["STEPBENCH_DSN"]
    schema = f"lang_{time.time_ns()}"
    with psycopg.connect(dsn, autocommit=True) as conn:
        conn.execute(sql.SQL("CREATE SCHEMA {}").format(sql.Identifier(schema)))
    conninfo = make_conninfo(dsn, options=f"-c search_path={schema}")
    builder, expected = workload(shape, nodes)
    millis = []
    with ConnectionPool(conninfo, min_size=0, max_size=32, kwargs={
        "autocommit": True, "prepare_threshold": 0, "row_factory": dict_row,
    }) as pool:
        saver = PostgresSaver(pool)
        saver.setup()
        graph = builder.compile(checkpointer=saver)
        for i in range(trials + 1):
            config = {"configurable": {"thread_id": f"run{i}"},
                      "max_concurrency": 12, "recursion_limit": nodes + 8}
            started = time.perf_counter_ns()
            returned = graph.invoke({"values": {}}, config=config, durability="sync")
            snapshot = graph.get_state(config)
            elapsed = time.perf_counter_ns() - started
            if snapshot.next or returned["values"] != expected or snapshot.values["values"] != expected:
                raise AssertionError(f"Invalid terminal output for {shape}, run {i}")
            if i:
                millis.append(elapsed / 1e6)
    return {"framework": "LangGraph", "shape": shape, "nodes": nodes, "milliseconds": millis}


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--shape", choices=("chain", "fanout"), default="chain")
    parser.add_argument("--nodes", type=int, default=32)
    parser.add_argument("--trials", type=int, default=5)
    config = parser.parse_args()
    print(json.dumps(run(config.shape, config.nodes, config.trials)))

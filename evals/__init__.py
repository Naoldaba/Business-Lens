"""Business Lens NL→SQL evaluation harness (spec §8/§9).

Runs the AI Data Analyst's question-understanding + NL→SQL pipeline over a
curated case set and reports execution-success / clarification / accuracy
metrics. It must pass in CI before any prompt or model change, so accuracy and
execution-success do not regress. See evals/README.md.
"""

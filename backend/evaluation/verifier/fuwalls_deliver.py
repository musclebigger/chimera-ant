"""A Harbor agent that only delivers an answer it is given.

fuwalls' Evaluation runs it once the Task Agents have answered a task: it puts
the answer at the task's artifact, the path in the task's environment its
verifier reads it at, and does nothing else, so that what is scored is the
answer as given.
"""

import shlex
from pathlib import Path, PurePosixPath

from harbor.agents.base import BaseAgent
from harbor.agents.options import AgentOptions
from harbor.environments.base import BaseEnvironment
from harbor.models.agent.context import AgentContext


class DeliverOptions(AgentOptions):
    answer: str  # the file the answer is in, on the machine Harbor runs on
    artifact: str  # where to put it, in the task's environment


class Deliver(BaseAgent):
    options_model = DeliverOptions

    @staticmethod
    def name() -> str:
        return "fuwalls-deliver"

    def version(self) -> str:
        return "1"

    async def setup(self, environment: BaseEnvironment) -> None:
        pass

    async def run(self, instruction: str, environment: BaseEnvironment, context: AgentContext) -> None:
        artifact = PurePosixPath(self.options.artifact)
        made = await environment.exec(command=f"mkdir -p {shlex.quote(str(artifact.parent))}", user="root")
        if made.return_code != 0:
            raise RuntimeError(f"cannot make {artifact.parent}: {made.stderr or made.stdout}")
        await environment.upload_file(Path(self.options.answer), str(artifact))
